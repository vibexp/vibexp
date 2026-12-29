package services

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	copyProvSourceTeamID = "44444444-4444-4444-8444-444444444444"
	copyProvID1          = "55555555-5555-4555-8555-555555555551"
	copyProvID2          = "55555555-5555-4555-8555-555555555552"
	copyOrgProvID1       = "66666666-6666-4666-8666-666666666661"
)

type modelCopyFixture struct {
	svc    *OrganizationModelProviderService
	repo   *repomocks.MockModelProviderRepository
	teams  *repomocks.MockTeamRepository
	enc    EncryptionServiceInterface
	events *auditEvents
}

func newModelCopyFixture(t *testing.T, role models.OrganizationRole) *modelCopyFixture {
	t.Helper()
	orgs := repomocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).Maybe()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	repo := repomocks.NewMockModelProviderRepository(t)
	teams := repomocks.NewMockTeamRepository(t)
	events := &auditEvents{}
	svc := NewOrganizationModelProviderService(
		repo, teams, enc, localDevProviderConfig(),
		NewOrganizationAuthorizationService(orgs, &auditEvents{}), events,
	)
	return &modelCopyFixture{svc: svc, repo: repo, teams: teams, enc: enc, events: events}
}

func sealTestSecret(t *testing.T, enc EncryptionServiceInterface, secret string) string {
	t.Helper()
	sealed, err := enc.Encrypt(secret)
	require.NoError(t, err)
	return sealed
}

func TestOrganizationModelProviders_CopyFromTeam_AllAndDefaultPromotion(t *testing.T) {
	ctx := context.Background()
	f := newModelCopyFixture(t, models.OrganizationRoleOwner)
	teamID := copyProvSourceTeamID
	url1, url2 := "https://api.one.test/v1", "https://api.two.test/v1"
	key1 := sealTestSecret(t, f.enc, "sk-copy-secret-one")

	f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
		ID: teamID, Name: "Core", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
		Return([]models.ModelProvider{
			{
				ID: copyProvID1, TeamID: &teamID, Name: "Primary", ProviderType: ProviderTypeOpenAICompatible,
				Model: "gpt-4o", BaseURL: &url1, IsDefault: true, APIKeyEncrypted: &key1, Configuration: "{}",
			},
			{
				ID: copyProvID2, TeamID: &teamID, Name: "Backup", ProviderType: ProviderTypeOpenAICompatible,
				Model: "gpt-4o-mini", BaseURL: &url2, IsDefault: false, Configuration: "{}",
			},
		}, 2, nil).Once()
	f.repo.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()

	var created []*models.ModelProvider
	f.repo.EXPECT().Create(mock.Anything, mock.Anything).Run(func(_ context.Context, p *models.ModelProvider) {
		p.ID = copyOrgProvID1
		created = append(created, p)
	}).Return(nil).Twice()

	res, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
	})
	require.NoError(t, err)
	require.Len(t, res.Copied, 2)
	assert.Empty(t, res.Replaced)
	assert.Empty(t, res.Skipped)
	assert.True(t, res.Copied[0].IsDefault, "team default becomes organization default when org has none")
	assert.True(t, res.Copied[0].HasAPIKey)
	assert.Nil(t, res.Copied[0].APIKeyEncrypted)
	assert.False(t, res.Copied[1].IsDefault)
	assert.False(t, res.Copied[1].HasAPIKey)

	require.Len(t, created, 2)
	require.NotNil(t, created[0].APIKeyEncrypted)
	assert.NotEqual(t, key1, *created[0].APIKeyEncrypted, "copied key re-encrypted with fresh nonce")
	plain, err := f.enc.Decrypt(*created[0].APIKeyEncrypted)
	require.NoError(t, err)
	assert.Equal(t, "sk-copy-secret-one", plain)
	require.Len(t, f.events.got, 1)
	meta := f.events.got[0].Metadata
	assert.Equal(t, "copy", meta["action"])
	assert.Equal(t, teamID, meta["source_team_id"])
	assert.Equal(t, "Core", meta["source_team_name"])
	assert.Equal(t, []string{"api_key"}, meta["changed_fields"])
	assert.Equal(t, 2, meta["copied_count"])
	assert.Equal(t, []string{"Primary", "Backup"}, meta["copied_names"])
}

func TestOrganizationModelProviders_CopyFromTeam_MidBatchErrorAuditsCommittedCopies(t *testing.T) {
	ctx := context.Background()
	f := newModelCopyFixture(t, models.OrganizationRoleOwner)
	teamID := copyProvSourceTeamID
	url1, url2 := "https://api.one.test/v1", "https://api.two.test/v1"
	key1 := sealTestSecret(t, f.enc, "sk-partial-one")

	f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
		ID: teamID, Name: "Core", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
		Return([]models.ModelProvider{
			{
				ID: copyProvID1, TeamID: &teamID, Name: "Primary", ProviderType: ProviderTypeOpenAICompatible,
				Model: "gpt-4o", BaseURL: &url1, IsDefault: true, APIKeyEncrypted: &key1, Configuration: "{}",
			},
			{
				ID: copyProvID2, TeamID: &teamID, Name: "Second", ProviderType: ProviderTypeOpenAICompatible,
				Model: "gpt-4o-mini", BaseURL: &url2, IsDefault: false, Configuration: "{}",
			},
		}, 2, nil).Once()
	f.repo.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
	f.repo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(p *models.ModelProvider) bool {
		return p.Name == "Primary"
	})).Return(nil).Once()
	f.repo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(p *models.ModelProvider) bool {
		return p.Name == "Second"
	})).Return(errors.New("db write failed")).Once()

	_, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
	})
	require.ErrorContains(t, err, "db write failed")
	require.Len(t, f.events.got, 1, "already-committed provider copy must still be audited")
	assert.Equal(t, 1, f.events.got[0].Metadata["copied_count"])
	assert.Equal(t, []string{"Primary"}, f.events.got[0].Metadata["copied_names"])
}

func TestOrganizationModelProviders_CopyFromTeam_SubsetSkippedAndReplace(t *testing.T) {
	ctx := context.Background()
	teamID := copyProvSourceTeamID
	orgID := testAuthzOrgID

	t.Run("skips duplicate identity instead of duplicating and preserves org default", func(t *testing.T) {
		f := newModelCopyFixture(t, models.OrganizationRoleAdmin)
		teamURL := "https://api.same.test/v1/"
		orgURL := "https://api.same.test/v1"
		newURL := "https://api.new.test/v1"

		f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, Name: "Core", OrganizationID: orgID,
		}, nil).Once()
		f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
			Return([]models.ModelProvider{
				{
					ID: copyProvID1, TeamID: &teamID, Name: "Shared", ProviderType: ProviderTypeOpenAICompatible,
					Model: "m1", BaseURL: &teamURL, IsDefault: false, Configuration: "{}",
				},
				{
					ID: copyProvID2, TeamID: &teamID, Name: "Added", ProviderType: ProviderTypeOpenAICompatible,
					Model: "m2", BaseURL: &newURL, IsDefault: true, Configuration: "{}",
				},
			}, 2, nil).Once()
		f.repo.EXPECT().ListForOrganization(mock.Anything, orgID).Return([]models.ModelProvider{
			{
				ID: copyOrgProvID1, OrganizationID: &orgID, Name: "Shared",
				ProviderType: "OPENAI_COMPATIBLE", Model: "m1", BaseURL: &orgURL, IsDefault: true, Configuration: "{}",
			},
		}, nil).Once()
		f.repo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(p *models.ModelProvider) bool {
			return p.Name == "Added" && !p.IsDefault
		})).Return(nil).Once()

		res, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, orgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
		})
		require.NoError(t, err)
		require.Len(t, res.Copied, 1)
		assert.Equal(t, "Added", res.Copied[0].Name)
		assert.False(t, res.Copied[0].IsDefault, "existing org default is preserved")
		require.Len(t, res.Skipped, 1)
		assert.Equal(t, copyProvID1, res.Skipped[0].SourceProviderID)
		assert.Equal(t, copyOrgProvID1, res.Skipped[0].ExistingProviderID)
		assert.Equal(t, models.SkippedModelProviderReasonAlreadyExists, res.Skipped[0].Reason)
	})

	t.Run("refuses same-name different-endpoint without replace before writing any row", func(t *testing.T) {
		f := newModelCopyFixture(t, models.OrganizationRoleOwner)
		teamURL := "https://team-endpoint.test/v1"
		orgURL := "https://org-endpoint.test/v1"

		f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, Name: "Core", OrganizationID: orgID,
		}, nil).Once()
		f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
			Return([]models.ModelProvider{
				{ID: copyProvID2, TeamID: &teamID, Name: "BrandNew", ProviderType: ProviderTypeOpenAICompatible, Model: "m"},
				{
					ID: copyProvID1, TeamID: &teamID, Name: "Primary",
					ProviderType: ProviderTypeOpenAICompatible, Model: "m", BaseURL: &teamURL,
				},
			}, 2, nil).Once()
		f.repo.EXPECT().ListForOrganization(mock.Anything, orgID).Return([]models.ModelProvider{
			{
				ID: copyOrgProvID1, OrganizationID: &orgID, Name: "Primary",
				ProviderType: ProviderTypeOpenAICompatible, Model: "m", BaseURL: &orgURL, IsDefault: true,
			},
		}, nil).Once()

		_, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, orgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID, Replace: false},
		})
		require.ErrorIs(t, err, ErrOrganizationSettingAlreadyExists)
		assert.Empty(t, f.events.got)
	})

	t.Run("replaces existing org provider when replace is true and supports provider_ids subset", func(t *testing.T) {
		f := newModelCopyFixture(t, models.OrganizationRoleOwner)
		teamURL := "https://team-endpoint.test/v1"
		orgURL := "https://org-endpoint.test/v1"
		sealed := sealTestSecret(t, f.enc, "sk-replaced-key")

		f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, Name: "Core", OrganizationID: orgID,
		}, nil).Once()
		f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
			Return([]models.ModelProvider{
				{
					ID: copyProvID1, TeamID: &teamID, Name: "Primary", ProviderType: ProviderTypeOpenAICompatible,
					Model: "gpt-4.1", BaseURL: &teamURL, APIKeyEncrypted: &sealed, Configuration: "{}",
				},
				{
					ID: copyProvID2, TeamID: &teamID, Name: "Ignored", ProviderType: ProviderTypeOpenAICompatible, Model: "m",
				},
			}, 2, nil).Once()
		f.repo.EXPECT().ListForOrganization(mock.Anything, orgID).Return([]models.ModelProvider{
			{
				ID: copyOrgProvID1, OrganizationID: &orgID, Name: "Primary", ProviderType: ProviderTypeOpenAICompatible,
				Model: "old", BaseURL: &orgURL, IsDefault: true, Version: 3, Configuration: "{}",
			},
		}, nil).Once()
		f.repo.EXPECT().Update(mock.Anything, mock.MatchedBy(func(p *models.ModelProvider) bool {
			return p.ID == copyOrgProvID1 && p.Model == "gpt-4.1" &&
				derefOrEmpty(p.BaseURL) == teamURL && p.IsDefault && p.Version == 3
		})).Return(nil).Once()

		res, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, orgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID, Replace: true},
			ProviderIDs:                   []string{copyProvID1, copyProvID1},
		})
		require.NoError(t, err)
		assert.Empty(t, res.Copied)
		assert.Empty(t, res.Skipped)
		require.Len(t, res.Replaced, 1)
		assert.Equal(t, copyOrgProvID1, res.Replaced[0].ID)
		assert.Equal(t, "gpt-4.1", res.Replaced[0].Model)
	})
}

func TestOrganizationModelProviders_CopyFromTeam_Guards(t *testing.T) {
	ctx := context.Background()
	teamID := copyProvSourceTeamID

	t.Run("refuses plain member", func(t *testing.T) {
		f := newModelCopyFixture(t, models.OrganizationRoleMember)
		_, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
		})
		require.ErrorIs(t, err, ErrPermissionDenied)
	})

	t.Run("refuses private workspace and foreign organization team", func(t *testing.T) {
		f := newModelCopyFixture(t, models.OrganizationRoleOwner)
		f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, OrganizationID: testAuthzOrgID, IsPersonal: true,
		}, nil).Once()
		_, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, OrganizationID: "99999999-9999-4999-8999-999999999999", IsPersonal: false,
		}, nil).Once()
		_, err = f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)
	})

	t.Run("returns 404 when source team has no providers or unknown provider_id", func(t *testing.T) {
		f := newModelCopyFixture(t, models.OrganizationRoleOwner)
		f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, OrganizationID: testAuthzOrgID,
		}, nil).Twice()
		f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
			Return(nil, 0, nil).Twice()

		_, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
		})
		require.ErrorIs(t, err, ErrSourceTeamSettingNotFound)

		_, err = f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
			ProviderIDs:                   []string{copyProvID1},
		})
		require.ErrorIs(t, err, ErrModelProviderNotFound)
	})
}

// TestOrganizationModelProviders_CopyFromTeam_AnswersRequestAndBindsEndpoint
// proves #1997 AC1 and the endpoint-binding note: the copied provider answers a
// ListModels request without re-entering the API key, and refuses to reuse the
// stored key for any other base_url or provider_type.
func TestOrganizationModelProviders_CopyFromTeam_AnswersRequestAndBindsEndpoint(t *testing.T) {
	ctx := context.Background()
	const rawSecret = "sk-live-model-copy-secret-98765"

	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if _, writeErr := w.Write([]byte(`{"data":[{"id":"gpt-4o","owned_by":"acme"}]}`)); writeErr != nil {
			t.Errorf("write mock model list response: %v", writeErr)
		}
	}))
	defer upstream.Close()

	f := newModelCopyFixture(t, models.OrganizationRoleOwner)
	teamID := copyProvSourceTeamID
	baseURL := upstream.URL
	srcCiphertext := sealTestSecret(t, f.enc, rawSecret)

	f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
		ID: teamID, Name: "Core", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
		Return([]models.ModelProvider{{
			ID: copyProvID1, TeamID: &teamID, Name: "Live LLM", ProviderType: ProviderTypeOpenAICompatible,
			Model: "gpt-4o", BaseURL: &baseURL, IsDefault: true, APIKeyEncrypted: &srcCiphertext, Configuration: "{}",
		}}, 1, nil).Once()
	f.repo.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()

	var stored *models.ModelProvider
	f.repo.EXPECT().Create(mock.Anything, mock.Anything).Run(func(_ context.Context, p *models.ModelProvider) {
		p.ID = copyOrgProvID1
		cp := *p
		stored = &cp
	}).Return(nil).Once()

	res, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
	})
	require.NoError(t, err)
	require.Len(t, res.Copied, 1)
	require.NotNil(t, stored)

	f.repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, copyOrgProvID1).Return(stored, nil)

	// 1. Answers request without api_key using the copied stored key.
	modelsList, err := f.svc.ListModels(ctx, testAuthzUserID, testAuthzOrgID, models.ListProviderModelsRequest{
		ProviderID:   copyOrgProvID1,
		ProviderType: ProviderTypeOpenAICompatible,
		BaseURL:      baseURL,
	})
	require.NoError(t, err)
	assert.True(t, modelsList.Supported)
	assert.Equal(t, "Bearer "+rawSecret, gotAuth)
	require.Len(t, modelsList.Models, 1)
	assert.Equal(t, "gpt-4o", modelsList.Models[0].ID)

	// 2. Stored key is refused for a different base_url or provider_type.
	_, err = f.svc.ListModels(ctx, testAuthzUserID, testAuthzOrgID, models.ListProviderModelsRequest{
		ProviderID:   copyOrgProvID1,
		ProviderType: ProviderTypeOpenAICompatible,
		BaseURL:      "https://attacker.example/v1",
	})
	require.ErrorIs(t, err, ErrModelProviderKeyRequired)

	otherURL := "https://attacker.example/v1"
	_, err = f.svc.Update(ctx, testAuthzUserID, testAuthzOrgID, copyOrgProvID1, models.UpdateModelProviderRequest{
		BaseURL: &otherURL,
	})
	require.ErrorIs(t, err, ErrModelProviderKeyRequired)
}

type fakeSMTPServer struct {
	addr         string
	closeFn      func()
	mu           sync.Mutex
	sawStartTLS  bool
	sawAuthPlain string
	sawData      string
}

func startFakeSMTPServer(t *testing.T, advertiseStartTLS bool) *fakeSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &fakeSMTPServer{addr: ln.Addr().String(), closeFn: func() {
		if closeErr := ln.Close(); closeErr != nil {
			t.Logf("close fake smtp listener: %v", closeErr)
		}
	}}
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go srv.handleConn(conn, advertiseStartTLS)
		}
	}()
	t.Cleanup(srv.closeFn)
	return srv
}

// fakeSMTPConn is one connection to the fake SMTP server: a buffered reader
// for client commands and a buffered writer for the server's replies.
type fakeSMTPConn struct {
	r *bufio.Reader
	w *bufio.Writer
}

// send writes one reply line and flushes it, reporting whether both succeeded.
func (c *fakeSMTPConn) send(line string) bool {
	if _, writeErr := c.w.WriteString(line + "\r\n"); writeErr != nil {
		return false
	}
	return c.w.Flush() == nil
}

func (s *fakeSMTPServer) handleConn(conn net.Conn, advertiseStartTLS bool) {
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			return
		}
	}()
	c := &fakeSMTPConn{r: bufio.NewReader(conn), w: bufio.NewWriter(conn)}
	if !c.send("220 fake-smtp.local ESMTP") {
		return
	}
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			return
		}
		if !s.handleCommand(c, strings.TrimSpace(line), advertiseStartTLS) {
			return
		}
	}
}

// handleCommand answers one SMTP command and reports whether the connection
// should stay open: false on QUIT or when reading a follow-up line fails.
func (s *fakeSMTPServer) handleCommand(c *fakeSMTPConn, cmd string, advertiseStartTLS bool) bool {
	upper := strings.ToUpper(cmd)
	switch {
	case strings.HasPrefix(upper, "EHLO") || strings.HasPrefix(upper, "HELO"):
		c.send("250-fake-smtp.local")
		if advertiseStartTLS {
			c.send("250-STARTTLS")
		}
		c.send("250 AUTH PLAIN")
	case upper == "STARTTLS":
		s.mu.Lock()
		s.sawStartTLS = true
		s.mu.Unlock()
		c.send("454 TLS not available in fake server")
	case strings.HasPrefix(upper, "AUTH PLAIN"):
		return s.handleAuthPlain(c, cmd)
	case strings.HasPrefix(upper, "MAIL FROM:") || strings.HasPrefix(upper, "RCPT TO:"):
		c.send("250 OK")
	case upper == "DATA":
		c.send("354 End data with <CR><LF>.<CR><LF>")
		body, ok := readFakeSMTPData(c.r)
		if !ok {
			return false
		}
		s.mu.Lock()
		s.sawData = body
		s.mu.Unlock()
		c.send("250 Queued")
	case upper == "QUIT":
		c.send("221 Bye")
		return false
	default:
		c.send("250 OK")
	}
	return true
}

// handleAuthPlain records the decoded AUTH PLAIN credentials, sent inline or
// after a 334 continuation, and reports false when the continuation read fails.
func (s *fakeSMTPServer) handleAuthPlain(c *fakeSMTPConn, cmd string) bool {
	payload := strings.TrimSpace(cmd[len("AUTH PLAIN"):])
	if payload == "" {
		c.send("334 ")
		next, readErr := c.r.ReadString('\n')
		if readErr != nil {
			return false
		}
		payload = strings.TrimSpace(next)
	}
	if raw, decErr := base64.StdEncoding.DecodeString(payload); decErr == nil {
		s.mu.Lock()
		s.sawAuthPlain = string(raw)
		s.mu.Unlock()
	}
	c.send("235 Authentication succeeded")
	return true
}

// readFakeSMTPData reads a DATA body up to the lone "." terminator line,
// reporting false when the connection fails first.
func readFakeSMTPData(r *bufio.Reader) (string, bool) {
	var body strings.Builder
	for {
		dline, readErr := r.ReadString('\n')
		if readErr != nil {
			return "", false
		}
		if strings.TrimRight(dline, "\r\n") == "." {
			return body.String(), true
		}
		body.WriteString(dline)
	}
}

func TestOrganizationEmailProvider_CopyFromTeam_PreservesTLSModeAndSendsTestEmail(t *testing.T) {
	ctx := context.Background()
	const rawSMTPPassword = "smtp-super-secret-password-42"

	// 1. Plain SMTP server (no STARTTLS advertised): verifies copied credentials
	// deliver a real test email without re-entering the password.
	plainSMTP := startFakeSMTPServer(t, false)
	host, port, err := net.SplitHostPort(plainSMTP.addr)
	require.NoError(t, err)

	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	srcCipher := sealTestSecret(t, enc, rawSMTPPassword)

	orgs := repomocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: models.OrganizationRoleOwner}, nil).Maybe()

	orgEmailRepo := repomocks.NewMockOrganizationEmailProviderRepository(t)
	teamEmailRepo := repomocks.NewMockTeamEmailProviderRepository(t)
	teams := repomocks.NewMockTeamRepository(t)
	users := repomocks.NewMockUserRepository(t)
	events := &auditEvents{}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	svc := NewOrganizationEmailProviderService(OrganizationEmailProviderServiceDeps{
		Repo:          orgEmailRepo,
		TeamRepo:      teamEmailRepo,
		Teams:         teams,
		InstanceRepo:  repomocks.NewMockInstanceEmailProviderRepository(t),
		UserRepo:      users,
		Enc:           enc,
		Config:        localDevProviderConfig(),
		Authz:         NewOrganizationAuthorizationService(orgs, &auditEvents{}),
		AuditRecorder: events,
		Logger:        logger,
	})

	fromName := "Acme Team"
	teamSettingsJSON := json.RawMessage(fmt.Sprintf(
		`{"host":%q,"port":%q,"username":"mailer@acme.test","tls_mode":"opportunistic"}`, host, port,
	))
	teams.EXPECT().GetByID(mock.Anything, copyProvSourceTeamID).Return(&models.Team{
		ID: copyProvSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	teamEmailRepo.EXPECT().GetByTeamID(mock.Anything, copyProvSourceTeamID).Return(&models.TeamEmailProvider{
		TeamID: copyProvSourceTeamID, ProviderType: EmailProviderTypeSMTP, Settings: teamSettingsJSON,
		SecretEncrypted: srcCipher, FromAddress: "noreply@acme.test", FromName: &fromName,
	}, nil).Once()
	orgEmailRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).
		Return(nil, repositories.ErrOrganizationEmailProviderNotFound).Once()

	var storedOrgEmail *models.OrganizationEmailProvider
	orgEmailRepo.EXPECT().Upsert(mock.Anything, mock.Anything).Run(func(_ context.Context, p *models.OrganizationEmailProvider) {
		cp := *p
		storedOrgEmail = &cp
	}).Return(nil).Once()

	view, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
		SourceTeamID: copyProvSourceTeamID,
	})
	require.NoError(t, err)
	require.NotNil(t, storedOrgEmail)
	require.NotNil(t, view.Settings)
	require.NotNil(t, view.Settings.SMTP)
	assert.Equal(t, "opportunistic", view.Settings.SMTP.TLSMode)
	assert.NotEqual(t, srcCipher, storedOrgEmail.SecretEncrypted, "copied secret re-encrypted with fresh nonce")

	// Send a real test email using the copied provider WITHOUT re-entering the password.
	orgEmailRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(storedOrgEmail, nil)
	users.EXPECT().GetByID(mock.Anything, testAuthzUserID).
		Return(&models.User{ID: testAuthzUserID, Email: "owner@acme.test"}, nil).Twice()

	testReq := models.UpsertTeamEmailProviderRequest{
		ProviderType: EmailProviderTypeSMTP,
		Settings: models.TeamEmailProviderSettings{
			SMTP: &models.SMTPProviderSettings{
				Host: host, Port: port, Username: "mailer@acme.test", TLSMode: view.Settings.SMTP.TLSMode,
			},
		},
		FromAddress: view.Provider.FromAddress,
		FromName:    view.Provider.FromName,
		Secret:      nil,
	}
	testRes, err := svc.Test(ctx, testAuthzUserID, testAuthzOrgID, testReq)
	require.NoError(t, err)
	assert.True(t, testRes.Success, "copied email provider sends test email: %s", testRes.Message)

	plainSMTP.mu.Lock()
	sawAuthPlain := plainSMTP.sawAuthPlain
	sawData := plainSMTP.sawData
	plainSMTP.mu.Unlock()
	assert.Contains(t, sawAuthPlain, rawSMTPPassword, "decrypted stored SMTP password used for AUTH PLAIN")
	assert.Contains(t, sawData, testEmailSubject)

	// 2. Verify non-default tls_mode ("starttls") is preserved from team -> org and enforced on the wire.
	startTLSSrv := startFakeSMTPServer(t, true)
	stHost, stPort, err := net.SplitHostPort(startTLSSrv.addr)
	require.NoError(t, err)
	startTLSSettings := json.RawMessage(fmt.Sprintf(
		`{"host":%q,"port":%q,"username":"mailer@acme.test","tls_mode":"starttls"}`, stHost, stPort,
	))
	teams.EXPECT().GetByID(mock.Anything, copyProvSourceTeamID).Return(&models.Team{
		ID: copyProvSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	teamEmailRepo.EXPECT().GetByTeamID(mock.Anything, copyProvSourceTeamID).Return(&models.TeamEmailProvider{
		TeamID: copyProvSourceTeamID, ProviderType: EmailProviderTypeSMTP, Settings: startTLSSettings,
		SecretEncrypted: srcCipher, FromAddress: "noreply@acme.test", FromName: &fromName,
	}, nil).Once()
	orgEmailRepo.EXPECT().Upsert(mock.Anything, mock.Anything).Run(func(_ context.Context, p *models.OrganizationEmailProvider) {
		cp := *p
		storedOrgEmail = &cp
	}).Return(nil).Once()

	startTLSView, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
		SourceTeamID: copyProvSourceTeamID, Replace: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "starttls", startTLSView.Settings.SMTP.TLSMode)

	orgEmailRepo.ExpectedCalls = nil
	orgEmailRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(storedOrgEmail, nil)
	startTLSTestReq := models.UpsertTeamEmailProviderRequest{
		ProviderType: EmailProviderTypeSMTP,
		Settings: models.TeamEmailProviderSettings{
			SMTP: &models.SMTPProviderSettings{
				Host: stHost, Port: stPort, Username: "mailer@acme.test", TLSMode: startTLSView.Settings.SMTP.TLSMode,
			},
		},
		FromAddress: startTLSView.Provider.FromAddress,
		FromName:    startTLSView.Provider.FromName,
		Secret:      nil,
	}
	_, err = svc.Test(ctx, testAuthzUserID, testAuthzOrgID, startTLSTestReq)
	require.NoError(t, err)
	startTLSSrv.mu.Lock()
	sawStartTLS := startTLSSrv.sawStartTLS
	startTLSSrv.mu.Unlock()
	assert.True(t, sawStartTLS, "copied tls_mode=starttls must negotiate STARTTLS on the wire")

	// Endpoint-binding rule: changing the host without passing secret is refused.
	badHostReq := startTLSTestReq
	badHostReq.Settings.SMTP = &models.SMTPProviderSettings{
		Host: "other-smtp.example", Port: stPort, Username: "mailer@acme.test", TLSMode: "starttls",
	}
	_, err = svc.Test(ctx, testAuthzUserID, testAuthzOrgID, badHostReq)
	require.ErrorIs(t, err, ErrTeamEmailProviderValidation)

	// AC3 proof: neither plaintext nor ciphertexts appear in audit events or logs.
	auditJSON, err := json.Marshal(events.got)
	require.NoError(t, err)
	for _, leaked := range []string{rawSMTPPassword, srcCipher, storedOrgEmail.SecretEncrypted} {
		assert.NotContains(t, string(auditJSON), leaked)
		assert.NotContains(t, logBuf.String(), leaked)
	}
}

func TestOrganizationEmailProvider_CopyFromTeam_GuardsAndReplace(t *testing.T) {
	ctx := context.Background()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	srcCipher := sealTestSecret(t, enc, "secret-email-guard")

	makeSvc := func(role models.OrganizationRole) (
		*OrganizationEmailProviderService,
		*repomocks.MockOrganizationEmailProviderRepository,
		*repomocks.MockTeamEmailProviderRepository,
		*repomocks.MockTeamRepository,
	) {
		orgs := repomocks.NewMockOrganizationRepository(t)
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).Maybe()
		orgRepo := repomocks.NewMockOrganizationEmailProviderRepository(t)
		teamRepo := repomocks.NewMockTeamEmailProviderRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		svc := NewOrganizationEmailProviderService(OrganizationEmailProviderServiceDeps{
			Repo: orgRepo, TeamRepo: teamRepo, Teams: teams,
			InstanceRepo: repomocks.NewMockInstanceEmailProviderRepository(t),
			Enc:          enc, Config: localDevProviderConfig(),
			Authz:  NewOrganizationAuthorizationService(orgs, &auditEvents{}),
			Logger: slog.New(slog.DiscardHandler),
		})
		return svc, orgRepo, teamRepo, teams
	}

	t.Run("refuses existing org email provider without replace and overwrites with replace", func(t *testing.T) {
		svc, orgRepo, teamRepo, teams := makeSvc(models.OrganizationRoleOwner)
		teamRow := &models.TeamEmailProvider{
			TeamID: copyProvSourceTeamID, ProviderType: EmailProviderTypeSMTP,
			Settings:        json.RawMessage(`{"host":"mail.team.test","port":"587","tls_mode":"starttls"}`),
			SecretEncrypted: srcCipher, FromAddress: "team@acme.test",
		}
		orgRow := &models.OrganizationEmailProvider{
			OrganizationID: testAuthzOrgID, ProviderType: EmailProviderTypeSMTP,
			Settings:        json.RawMessage(`{"host":"mail.org.test","port":"587"}`),
			SecretEncrypted: srcCipher, FromAddress: "org@acme.test",
		}
		teams.EXPECT().GetByID(mock.Anything, copyProvSourceTeamID).Return(&models.Team{
			ID: copyProvSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
		}, nil).Twice()
		teamRepo.EXPECT().GetByTeamID(mock.Anything, copyProvSourceTeamID).Return(teamRow, nil).Twice()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(orgRow, nil).Twice()

		_, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: copyProvSourceTeamID, Replace: false,
		})
		require.ErrorIs(t, err, ErrOrganizationSettingAlreadyExists)

		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(p *models.OrganizationEmailProvider) bool {
			return p.FromAddress == "team@acme.test" && strings.Contains(string(p.Settings), `"tls_mode":"starttls"`)
		})).Return(nil).Once()
		view, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: copyProvSourceTeamID, Replace: true,
		})
		require.NoError(t, err)
		assert.Equal(t, "starttls", view.Settings.SMTP.TLSMode)
	})

	t.Run("refuses private workspace, foreign org, missing team row, and plain member", func(t *testing.T) {
		memberSvc, _, _, _ := makeSvc(models.OrganizationRoleMember)
		_, err := memberSvc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: copyProvSourceTeamID,
		})
		require.ErrorIs(t, err, ErrPermissionDenied)

		svc, _, teamRepo, teams := makeSvc(models.OrganizationRoleOwner)
		teams.EXPECT().GetByID(mock.Anything, copyProvSourceTeamID).Return(&models.Team{
			ID: copyProvSourceTeamID, OrganizationID: testAuthzOrgID, IsPersonal: true,
		}, nil).Once()
		_, err = svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: copyProvSourceTeamID,
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		teams.EXPECT().GetByID(mock.Anything, copyProvSourceTeamID).Return(&models.Team{
			ID: copyProvSourceTeamID, OrganizationID: "99999999-9999-4999-8999-999999999999", IsPersonal: false,
		}, nil).Once()
		_, err = svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: copyProvSourceTeamID,
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		teams.EXPECT().GetByID(mock.Anything, copyProvSourceTeamID).Return(&models.Team{
			ID: copyProvSourceTeamID, OrganizationID: testAuthzOrgID, IsPersonal: false,
		}, nil).Once()
		teamRepo.EXPECT().GetByTeamID(mock.Anything, copyProvSourceTeamID).
			Return(nil, repositories.ErrTeamEmailProviderNotFound).Once()
		_, err = svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: copyProvSourceTeamID,
		})
		require.ErrorIs(t, err, ErrSourceTeamSettingNotFound)
	})
}

// TestOrganizationModelProviders_CopyFromTeam_NoSecretLeak proves AC3 for model
// providers: neither plaintext API key nor encrypted ciphertexts appear in the
// serialized response, audit events, or log output.
func TestOrganizationModelProviders_CopyFromTeam_NoSecretLeak(t *testing.T) {
	ctx := context.Background()
	const rawKey = "sk-ultra-secret-model-key-never-leak"

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	f := newModelCopyFixture(t, models.OrganizationRoleOwner)
	teamID := copyProvSourceTeamID
	url := "https://api.secret.test/v1"
	srcCipher := sealTestSecret(t, f.enc, rawKey)

	f.teams.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
		ID: teamID, Name: "Core", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	f.repo.EXPECT().List(mock.Anything, teamID, repositories.ModelProviderFilters{Page: 1, Limit: 100}).
		Return([]models.ModelProvider{{
			ID: copyProvID1, TeamID: &teamID, Name: "Secret LLM", ProviderType: ProviderTypeOpenAICompatible,
			Model: "gpt-4o", BaseURL: &url, IsDefault: true, APIKeyEncrypted: &srcCipher, Configuration: `{"token":"cfg"}`,
		}}, 1, nil).Once()
	f.repo.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()

	var dstCipher string
	f.repo.EXPECT().Create(mock.Anything, mock.Anything).Run(func(_ context.Context, p *models.ModelProvider) {
		p.ID = copyOrgProvID1
		if p.APIKeyEncrypted != nil {
			dstCipher = *p.APIKeyEncrypted
		}
	}).Return(nil).Once()

	res, err := f.svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: OrganizationSettingsCopyInput{SourceTeamID: teamID},
	})
	require.NoError(t, err)
	require.NotEmpty(t, dstCipher)

	respJSON, err := json.Marshal(res)
	require.NoError(t, err)
	auditJSON, err := json.Marshal(f.events.got)
	require.NoError(t, err)

	for _, secret := range []string{rawKey, srcCipher, dstCipher} {
		assert.NotContains(t, string(respJSON), secret)
		assert.NotContains(t, string(auditJSON), secret)
		assert.NotContains(t, logBuf.String(), secret)
	}
}

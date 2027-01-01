package services

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestParsePromptReferences(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []promptRef
	}{
		{name: "no references", body: "plain text", want: nil},
		{
			name: "explicit reference",
			body: "use @prompt:base now",
			want: []promptRef{{Start: 4, End: 16, Slug: "base", Explicit: true}},
		},
		{
			name: "explicit at start of body",
			body: "@prompt:a-b_1",
			want: []promptRef{{Start: 0, End: 13, Slug: "a-b_1", Explicit: true}},
		},
		{
			name: "email is a legacy match, never explicit",
			body: "mail@shaharia.com",
			want: []promptRef{{Start: 4, End: 13, Slug: "shaharia"}},
		},
		{
			name: "git remote is a legacy match",
			body: "git@github.com:o/r",
			want: []promptRef{{Start: 3, End: 10, Slug: "github"}},
		},
		{
			name: "handle is a legacy match",
			body: "ping @hello",
			want: []promptRef{{Start: 5, End: 11, Slug: "hello"}},
		},
		{
			// A word character before @prompt: makes it literal; only the bare
			// @prompt legacy match remains, exactly as before #1097.
			name: "explicit preceded by a word character is not explicit",
			body: "mail@prompt:x",
			want: []promptRef{{Start: 4, End: 11, Slug: "prompt"}},
		},
		{
			name: "adjacent explicit references with overlapping slugs",
			body: "@prompt:ab @prompt:abc",
			want: []promptRef{
				{Start: 0, End: 10, Slug: "ab", Explicit: true},
				{Start: 11, End: 22, Slug: "abc", Explicit: true},
			},
		},
		{
			name: "explicit and legacy mixed, in body order",
			body: "@legacy then (@prompt:x)",
			want: []promptRef{
				{Start: 0, End: 7, Slug: "legacy"},
				{Start: 14, End: 23, Slug: "x", Explicit: true},
			},
		},
		{
			name: "escaped @@ never parses",
			body: escapedAtSentinel + "prompt:x",
			want: nil,
		},
		{
			name: "cross-team explicit reference",
			body: "use @prompt:org-brain/style-guide now",
			want: []promptRef{{Start: 4, End: 33, TeamSlug: "org-brain", Slug: "style-guide", Explicit: true}},
		},
		{
			name: "cross-team explicit at start of body",
			body: "@prompt:team_1/slug-2",
			want: []promptRef{{Start: 0, End: 21, TeamSlug: "team_1", Slug: "slug-2", Explicit: true}},
		},
		{
			name: "cross-team preceded by word character is not explicit",
			body: "mail@prompt:org/guide",
			want: []promptRef{{Start: 4, End: 11, Slug: "prompt"}},
		},
		{
			name: "bare @team/slug stays legacy @team, never cross-team",
			body: "see @org/guide",
			want: []promptRef{{Start: 4, End: 8, Slug: "org"}},
		},
		{
			name: "mixed bare, local explicit, and cross-team explicit in body order",
			body: "@local @prompt:own @prompt:org/shared",
			want: []promptRef{
				{Start: 0, End: 6, Slug: "local"},
				{Start: 7, End: 18, Slug: "own", Explicit: true},
				{Start: 19, End: 37, TeamSlug: "org", Slug: "shared", Explicit: true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, parsePromptReferences(tt.body))
		})
	}
}

// renderRefs renders body with the given options. Prompts in existing resolve;
// slugs in missing are not found. Any other lookup fails the test, because the
// mockery mock rejects an unexpected call: that is the "never resolved" guard.
func renderRefs(
	t *testing.T, body string, existing map[string]string, missing []string,
	placeholders map[string]string, opts RenderOptions,
) (*models.RenderPromptResponse, error) {
	t.Helper()
	mockRepo := mocks.NewMockPromptRepository(t)
	service := createTestPromptService(mockRepo, nil)
	mockRepo.On("GetBySlug", mock.AnythingOfType("context.backgroundCtx"), "user-123", "team-123", "test-prompt").
		Return(&models.Prompt{ID: "prompt-123", Body: body, UserID: "user-123", TeamID: "team-123"}, nil)
	for slug, refBody := range existing {
		mockRepo.On("GetBySlugInTeam", mock.AnythingOfType("context.backgroundCtx"), "team-123", slug).
			Return(&models.Prompt{ID: slug + "-id", Slug: slug, Body: refBody, TeamID: "team-123"}, nil)
	}
	for _, slug := range missing {
		mockRepo.On("GetBySlugInTeam", mock.AnythingOfType("context.backgroundCtx"), "team-123", slug).
			Return(nil, repositories.ErrPromptNotFound)
	}
	return service.RenderPrompt("user-123", "team-123", "test-prompt", placeholders, opts)
}

func TestRenderPrompt_ExplicitReferences(t *testing.T) {
	const literal = "Mail mail@shaharia.com, ping @hello, push to git@github.com:o/r"
	strict := RenderOptions{Strict: true}

	t.Run("strict leaves literal @ text alone and never looks it up", func(t *testing.T) {
		response, err := renderRefs(t, literal, nil, nil, nil, strict)

		require.NoError(t, err)
		assert.Equal(t, literal, response.RenderedBody)
		assert.Empty(t, response.Warnings)
		assert.Empty(t, response.ReferencesUsed)
	})

	t.Run("default mode: unresolved bare @words produce no warnings", func(t *testing.T) {
		response, err := renderRefs(t, literal, nil, []string{"shaharia", "hello", "github"}, nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, literal, response.RenderedBody)
		assert.Empty(t, response.Warnings)
	})

	t.Run("explicit reference expands in both modes", func(t *testing.T) {
		for _, opts := range []RenderOptions{{}, strict} {
			response, err := renderRefs(t, "A @prompt:x B", map[string]string{"x": "X"}, nil, nil, opts)

			require.NoError(t, err)
			assert.Equal(t, "A X B", response.RenderedBody)
			assert.Equal(t, []string{"x"}, response.ReferencesUsed)
			assert.Empty(t, response.Warnings)
		}
	})

	t.Run("default mode warns on an unresolved explicit reference", func(t *testing.T) {
		response, err := renderRefs(t, "A @prompt:nope B", nil, []string{"nope"}, nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, "A @prompt:nope B", response.RenderedBody)
		assert.Equal(t, []string{"Reference not found: @prompt:nope"}, response.Warnings)
	})

	t.Run("strict fails on unresolved explicit references, naming each once", func(t *testing.T) {
		response, err := renderRefs(t, "@prompt:nope @prompt:gone @prompt:nope",
			nil, []string{"nope", "gone"}, nil, strict)

		require.Error(t, err)
		assert.Nil(t, response)
		var unresolved *ErrUnresolvedReferences
		require.ErrorAs(t, err, &unresolved)
		assert.Equal(t, []string{"nope", "gone"}, unresolved.Slugs)
		assert.Equal(t, "unresolved prompt references: nope, gone", err.Error())
	})

	t.Run("strict fails on an unresolved explicit reference in a nested body", func(t *testing.T) {
		_, err := renderRefs(t, "@prompt:outer", map[string]string{"outer": "hi @prompt:inner"},
			[]string{"inner"}, nil, strict)

		var unresolved *ErrUnresolvedReferences
		require.ErrorAs(t, err, &unresolved)
		assert.Equal(t, []string{"inner"}, unresolved.Slugs)
	})

	t.Run("legacy bare reference still expands in default mode", func(t *testing.T) {
		response, err := renderRefs(t, "A @x B", map[string]string{"x": "X"}, nil, nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, "A X B", response.RenderedBody)
		assert.Equal(t, []string{"x"}, response.ReferencesUsed)
	})

	t.Run("legacy bare reference is literal text in strict mode, at any depth", func(t *testing.T) {
		response, err := renderRefs(t, "A @x B @prompt:outer",
			map[string]string{"outer": "nested @x"}, nil, nil, strict)

		require.NoError(t, err)
		assert.Equal(t, "A @x B nested @x", response.RenderedBody)
		assert.Equal(t, []string{"outer"}, response.ReferencesUsed)
	})

	t.Run("placeholder values are inserted verbatim, never resolved", func(t *testing.T) {
		values := map[string]string{"a": "@prompt:x", "b": "git@github.com:o/r"}
		for _, opts := range []RenderOptions{{}, strict} {
			response, err := renderRefs(t, "{{a}} and {{b}}", nil, nil, values, opts)

			require.NoError(t, err)
			assert.Equal(t, "@prompt:x and git@github.com:o/r", response.RenderedBody)
			assert.Empty(t, response.Warnings)
			assert.Empty(t, response.ReferencesUsed)
		}
	})

	t.Run("overlapping slugs each expand to their own prompt", func(t *testing.T) {
		response, err := renderRefs(t, "@prompt:ab and @prompt:abc",
			map[string]string{"ab": "AB", "abc": "ABC"}, nil, nil, strict)

		require.NoError(t, err)
		assert.Equal(t, "AB and ABC", response.RenderedBody)
		assert.ElementsMatch(t, []string{"ab", "abc"}, response.ReferencesUsed)
	})

	t.Run("legacy overlapping slugs no longer clobber each other", func(t *testing.T) {
		response, err := renderRefs(t, "@ab and @abc",
			map[string]string{"ab": "AB", "abc": "ABC"}, nil, nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, "AB and ABC", response.RenderedBody)
	})

	t.Run("explicit after a word character is literal", func(t *testing.T) {
		response, err := renderRefs(t, "mail@prompt:x", nil, nil, nil, strict)

		require.NoError(t, err)
		assert.Equal(t, "mail@prompt:x", response.RenderedBody)
		assert.Empty(t, response.Warnings)
	})

	t.Run("escaped @@prompt:x renders as literal @prompt:x", func(t *testing.T) {
		response, err := renderRefs(t, "write @@prompt:x to reference", nil, nil, nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, "write @prompt:x to reference", response.RenderedBody)
		assert.Empty(t, response.Warnings)
	})
}

func TestExtractAllPlaceholders_ExplicitAndLegacyReferences(t *testing.T) {
	mockRepo := mocks.NewMockPromptRepository(t)
	service := createTestPromptService(mockRepo, nil)
	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "a").
		Return(&models.Prompt{ID: "a-id", Slug: "a", Body: "{{y}}"}, nil)
	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "b").
		Return(&models.Prompt{ID: "b-id", Slug: "b", Body: "{{z}}"}, nil)
	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "example").
		Return(nil, repositories.ErrPromptNotFound)

	keys, err := service.ExtractAllPlaceholders("team-123", "{{x}} @prompt:a @b me@example.com", map[string]bool{})

	require.NoError(t, err)
	assert.Equal(t, []string{"x", "y", "z"}, keys)
}

func TestUpdatePromptReferences_RecordsExplicitAndResolvedLegacy(t *testing.T) {
	mockRepo := mocks.NewMockPromptRepository(t)
	refRepo := mocks.NewMockPromptReferenceRepository(t)
	service := NewPromptService(PromptServiceDeps{
		Repo:    mockRepo,
		RefRepo: refRepo,
		Authz:   allowAllAuthz{},
		Logger:  func() *slog.Logger { l, _ := logtest.New(); return l }(),
	})

	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "ab").
		Return(&models.Prompt{ID: "ab-id", Slug: "ab"}, nil)
	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "abc").
		Return(&models.Prompt{ID: "abc-id", Slug: "abc"}, nil)
	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "legacy").
		Return(&models.Prompt{ID: "legacy-id", Slug: "legacy"}, nil)
	mockRepo.On("GetBySlugInTeam", mock.Anything, "team-123", "example").
		Return(nil, repositories.ErrPromptNotFound)
	refRepo.On("DeleteByPromptID", mock.Anything, "prompt-1").Return(nil)

	var stored []string
	refRepo.On("CreateBatch", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			for _, ref := range args.Get(1).([]models.PromptReference) {
				assert.Equal(t, "prompt-1", ref.PromptID)
				stored = append(stored, ref.ReferencedPromptID)
			}
		}).Return(nil)

	err := service.updatePromptReferences(context.Background(), "team-123", "prompt-1",
		"@prompt:ab @prompt:abc @legacy me@example.com @@prompt:escaped")

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"ab-id", "abc-id", "legacy-id"}, stored)
}

func TestHasCrossTeamPromptReference(t *testing.T) {
	assert.True(t, hasCrossTeamPromptReference("Use @prompt:org/guide"))
	assert.True(t, hasCrossTeamPromptReference("@prompt:team_1/p-2 and @local"))
	assert.False(t, hasCrossTeamPromptReference("Use @prompt:local and @bare"))
	assert.False(t, hasCrossTeamPromptReference("Escaped @@prompt:org/guide"))
	assert.False(t, hasCrossTeamPromptReference("Email mail@prompt:org/guide"))
	assert.False(t, hasCrossTeamPromptReference("Bare @org/guide is not cross-team"))
}

func newSharedRefPromptService(
	t *testing.T,
	repo repositories.PromptRepository,
	refRepo repositories.PromptReferenceRepository,
	teamShareRepo repositories.TeamShareRepository,
	promptShareRepo repositories.PromptShareRepository,
) *PromptService {
	t.Helper()
	return newSharedRefPromptServiceWithAccess(
		t, repo, refRepo, teamShareRepo,
		staticTeamAccessResolver{access: TeamAccess{Level: TeamAccessShared}},
		promptShareRepo,
	)
}

func newSharedRefPromptServiceWithAccess(
	t *testing.T,
	repo repositories.PromptRepository,
	refRepo repositories.PromptReferenceRepository,
	teamShareRepo repositories.TeamShareRepository,
	teamAccess TeamAccessResolver,
	promptShareRepo repositories.PromptShareRepository,
) *PromptService {
	t.Helper()
	logger, _ := logtest.New()
	return NewPromptService(PromptServiceDeps{
		Repo:            repo,
		RefRepo:         refRepo,
		TeamShareRepo:   teamShareRepo,
		TeamAccess:      teamAccess,
		PromptShareRepo: promptShareRepo,
		Authz:           allowAllAuthz{},
		Logger:          logger,
	})
}

func TestRenderPrompt_SharedTeamReferences(t *testing.T) {
	const (
		teamA = "team-a"
		teamB = "team-b"
		teamC = "team-c"
	)

	t.Run("inlines shared team prompt in default and strict mode", func(t *testing.T) {
		for _, opts := range []RenderOptions{{}, {Strict: true}} {
			repo := mocks.NewMockPromptRepository(t)
			teamShares := mocks.NewMockTeamShareRepository(t)
			svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

			repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "review").
				Return(&models.Prompt{
					ID: "p-a", Slug: "review", TeamID: teamA,
					Body: "Intro @prompt:org-brain/guide {{lang}}",
				}, nil).Once()
			teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
				Return([]models.SharedTeamRef{{ID: teamB, Name: "Org Brain", Slug: "org-brain"}}, nil).Once()
			repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "guide").
				Return(&models.Prompt{
					ID: "p-b", Slug: "guide", TeamID: teamB,
					Body: "SHARED {{tone}}",
				}, nil).Once()

			resp, err := svc.RenderPrompt("u1", teamA, "review",
				map[string]string{"lang": "Go", "tone": "direct"}, opts)

			require.NoError(t, err)
			assert.Equal(t, "Intro SHARED direct Go", resp.RenderedBody)
			assert.Equal(t, []string{"org-brain/guide"}, resp.ReferencesUsed)
			assert.Empty(t, resp.Warnings)
		}
	})

	t.Run("nested bare references inside shared prompt resolve in shared prompt's own team", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "root").
			Return(&models.Prompt{
				ID: "p-a", Slug: "root", TeamID: teamA,
				Body: "@prompt:local-rule | @prompt:org-brain/guide",
			}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamA, "local-rule").
			Return(&models.Prompt{ID: "p-a-local", Slug: "local-rule", TeamID: teamA, Body: "TEAM-A-LOCAL"}, nil).Once()
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Org Brain", Slug: "org-brain"}}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "guide").
			Return(&models.Prompt{
				ID: "p-b", Slug: "guide", TeamID: teamB,
				Body: "GUIDE(@prompt:nested-a + @nested-b)",
			}, nil).Once()
		// Both nested bare refs MUST resolve in teamB, never teamA.
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "nested-a").
			Return(&models.Prompt{ID: "p-b-na", Slug: "nested-a", TeamID: teamB, Body: "B-NA"}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "nested-b").
			Return(&models.Prompt{ID: "p-b-nb", Slug: "nested-b", TeamID: teamB, Body: "B-NB"}, nil).Once()

		resp, err := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, "TEAM-A-LOCAL | GUIDE(B-NA + B-NB)", resp.RenderedBody)
		assert.Equal(t, []string{"local-rule", "org-brain/guide", "nested-a", "nested-b"}, resp.ReferencesUsed)
		assert.Empty(t, resp.Warnings)
	})

	t.Run("same slug in root and shared team is not falsely flagged as a cycle", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "guide").
			Return(&models.Prompt{
				ID: "p-a", Slug: "guide", TeamID: teamA,
				Body: "Local extends @prompt:org-brain/guide",
			}, nil).Once()
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Org Brain", Slug: "org-brain"}}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "guide").
			Return(&models.Prompt{ID: "p-b", Slug: "guide", TeamID: teamB, Body: "ORG GUIDE"}, nil).Once()

		resp, err := svc.RenderPrompt("u1", teamA, "guide", nil, RenderOptions{Strict: true})

		require.NoError(t, err)
		assert.Equal(t, "Local extends ORG GUIDE", resp.RenderedBody)
	})

	t.Run("cross-team circular reference fails safely", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "p-a").
			Return(&models.Prompt{
				ID: "id-a", Slug: "p-a", TeamID: teamA,
				Body: "A -> @prompt:team-b/p-b",
			}, nil).Once()
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Team B", Slug: "team-b"}}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "p-b").
			Return(&models.Prompt{
				ID: "id-b", Slug: "p-b", TeamID: teamB,
				Body: "B -> @prompt:team-a/p-a",
			}, nil).Once()
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamB, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamA, Name: "Team A", Slug: "team-a"}}, nil).Once()

		resp, err := svc.RenderPrompt("u1", teamA, "p-a", nil, RenderOptions{})

		require.Error(t, err)
		assert.Nil(t, resp)
		assert.Contains(t, err.Error(), "circular reference")
	})

	t.Run("nested cycle inside shared team fails safely", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "root").
			Return(&models.Prompt{
				ID: "id-a", Slug: "root", TeamID: teamA,
				Body: "@prompt:org/p1",
			}, nil).Once()
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Org", Slug: "org"}}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "p1").
			Return(&models.Prompt{ID: "id-b1", Slug: "p1", TeamID: teamB, Body: "@prompt:p2"}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "p2").
			Return(&models.Prompt{ID: "id-b2", Slug: "p2", TeamID: teamB, Body: "@prompt:p1"}, nil).Once()

		resp, err := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{})

		require.Error(t, err)
		assert.Nil(t, resp)
		assert.Contains(t, err.Error(), "circular reference")
	})

	t.Run("does not transitively expose a third team not shared with root team", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "root").
			Return(&models.Prompt{
				ID: "id-a", Slug: "root", TeamID: teamA,
				Body: "Start @prompt:team-b/p-b",
			}, nil).Once()
		// teamB is shared with teamA, but teamC is ONLY shared with teamB.
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Team B", Slug: "team-b"}}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "p-b").
			Return(&models.Prompt{
				ID: "id-b", Slug: "p-b", TeamID: teamB,
				Body: "B says @prompt:team-c/secret",
			}, nil).Once()
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamB, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamC, Name: "Team C", Slug: "team-c"}}, nil).Once()
		// GetBySlugInTeam for teamC must NEVER be called!

		resp, err := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{})

		require.NoError(t, err)
		assert.Equal(t, "Start B says @prompt:team-c/secret", resp.RenderedBody)
		assert.Equal(t, []string{"Reference not found: @prompt:team-c/secret"}, resp.Warnings)
	})

	t.Run("unshared team is unresolved and exposes nothing in default and strict mode", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "root").
			Return(&models.Prompt{
				ID: "id-a", Slug: "root", TeamID: teamA,
				Body: "Ref @prompt:secret-team/secret-prompt",
			}, nil).Times(2)
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{}, nil).Times(2)

		resp, err := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{})
		require.NoError(t, err)
		assert.Equal(t, "Ref @prompt:secret-team/secret-prompt", resp.RenderedBody)
		assert.Equal(t, []string{"Reference not found: @prompt:secret-team/secret-prompt"}, resp.Warnings)
		assert.Empty(t, resp.ReferencesUsed)

		strictResp, strictErr := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{Strict: true})
		require.Error(t, strictErr)
		assert.Nil(t, strictResp)
		var unresolved *ErrUnresolvedReferences
		require.ErrorAs(t, strictErr, &unresolved)
		assert.Equal(t, []string{"secret-team/secret-prompt"}, unresolved.Slugs)
	})

	t.Run("removing share turns reference unresolved on next render", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		promptA := &models.Prompt{ID: "id-a", Slug: "root", TeamID: teamA, Body: "Use @prompt:org/guide"}
		repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "root").Return(promptA, nil).Times(2)
		// First render: share active.
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Org", Slug: "org"}}, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "guide").
			Return(&models.Prompt{ID: "id-b", Slug: "guide", TeamID: teamB, Body: "ORG CONTENT"}, nil).Once()
		// Second render: share removed.
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{}, nil).Once()

		first, err := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{})
		require.NoError(t, err)
		assert.Equal(t, "Use ORG CONTENT", first.RenderedBody)

		second, err := svc.RenderPrompt("u1", teamA, "root", nil, RenderOptions{})
		require.NoError(t, err)
		assert.Equal(t, "Use @prompt:org/guide", second.RenderedBody)
		assert.Equal(t, []string{"Reference not found: @prompt:org/guide"}, second.Warnings)
	})

	t.Run("share reader of root team cannot transitively read an unshared third team", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		// Caller is a share reader of teamA, with NO access to teamB.
		access := stubTeamAccessResolver{
			teamA: {Level: TeamAccessShared},
			teamB: {Level: TeamAccessNone},
		}
		svc := newSharedRefPromptServiceWithAccess(t, repo, nil, teamShares, access, nil)

		repo.EXPECT().GetBySlug(mock.Anything, "reader-c", teamA, "root").
			Return(&models.Prompt{
				ID: "id-a", Slug: "root", TeamID: teamA,
				Body: "See @prompt:team-b/secret",
			}, nil).Times(2)
		teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
			Return([]models.SharedTeamRef{{ID: teamB, Name: "Team B", Slug: "team-b"}}, nil).Times(2)
		// GetBySlugInTeam for teamB must NEVER be called.

		resp, err := svc.RenderPrompt("reader-c", teamA, "root", nil, RenderOptions{})
		require.NoError(t, err)
		assert.Equal(t, "See @prompt:team-b/secret", resp.RenderedBody)
		assert.Equal(t, []string{"Reference not found: @prompt:team-b/secret"}, resp.Warnings)

		keys, err := svc.GetPromptPlaceholders("reader-c", teamA, "root")
		require.NoError(t, err)
		assert.Empty(t, keys)
	})

	t.Run("RenderPromptBody never expands cross-team references for embeddings", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		teamShares := mocks.NewMockTeamShareRepository(t)
		svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

		repo.EXPECT().GetBySlugInTeam(mock.Anything, teamA, "local").
			Return(&models.Prompt{ID: "id-l", Slug: "local", TeamID: teamA, Body: "LOCAL"}, nil).Once()
		// ListSharedSourceTeams must NEVER be called.

		out, err := svc.RenderPromptBody(teamA, "@prompt:local and @prompt:org/secret")
		require.NoError(t, err)
		assert.Equal(t, "LOCAL and @prompt:org/secret", out)
	})
}

func TestExtractAllPlaceholders_LegacyVisitedRootSlugDoesNotSkipSharedTeamSameSlug(t *testing.T) {
	const (
		teamA = "team-a"
		teamB = "team-b"
	)
	repo := mocks.NewMockPromptRepository(t)
	teamShares := mocks.NewMockTeamShareRepository(t)
	svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

	teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
		Return([]models.SharedTeamRef{{ID: teamB, Name: "Org", Slug: "org"}}, nil).Once()
	repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "guide").
		Return(&models.Prompt{ID: "p-b", Slug: "guide", TeamID: teamB, Body: "@prompt:helper"}, nil).Once()
	repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "helper").
		Return(&models.Prompt{ID: "p-b-h", Slug: "helper", TeamID: teamB, Body: "{{from_shared_helper}}"}, nil).Once()

	// Legacy bare-slug visited entry "helper" applies only to rootTeamID (teamA),
	// never to teamB's own unrelated "helper" prompt.
	keys, err := svc.ExtractAllPlaceholders(teamA, "@prompt:org/guide", map[string]bool{"helper": true})
	require.NoError(t, err)
	assert.Equal(t, []string{"from_shared_helper"}, keys)
}

func TestExtractAllPlaceholders_SharedTeamReferences(t *testing.T) {
	const (
		teamA = "team-a"
		teamB = "team-b"
	)
	repo := mocks.NewMockPromptRepository(t)
	teamShares := mocks.NewMockTeamShareRepository(t)
	svc := newSharedRefPromptService(t, repo, nil, teamShares, nil)

	repo.EXPECT().GetBySlug(mock.Anything, "u1", teamA, "root").
		Return(&models.Prompt{
			ID: "p-a", Slug: "root", TeamID: teamA,
			Body: "{{root_var}} @prompt:org/guide @prompt:unshared/secret",
		}, nil).Once()
	teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
		Return([]models.SharedTeamRef{{ID: teamB, Name: "Org", Slug: "org"}}, nil).Once()
	repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "guide").
		Return(&models.Prompt{
			ID: "p-b", Slug: "guide", TeamID: teamB,
			Body: "{{shared_var}} @prompt:helper",
		}, nil).Once()
	repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "helper").
		Return(&models.Prompt{
			ID: "p-b-h", Slug: "helper", TeamID: teamB,
			Body: "{{nested_var}} {{root_var}}",
		}, nil).Once()

	keys, err := svc.GetPromptPlaceholders("u1", teamA, "root")

	require.NoError(t, err)
	assert.Equal(t, []string{"root_var", "shared_var", "nested_var"}, keys)
}

func TestUpdatePromptReferences_SharedTeamEdges(t *testing.T) {
	const (
		teamA = "team-a"
		teamB = "team-b"
	)
	repo := mocks.NewMockPromptRepository(t)
	refRepo := mocks.NewMockPromptReferenceRepository(t)
	teamShares := mocks.NewMockTeamShareRepository(t)
	svc := newSharedRefPromptService(t, repo, refRepo, teamShares, nil)

	refRepo.EXPECT().DeleteByPromptID(mock.Anything, "prompt-a").Return(nil).Once()
	teamShares.EXPECT().ListSharedSourceTeams(mock.Anything, teamA, (*string)(nil)).
		Return([]models.SharedTeamRef{{ID: teamB, Name: "Org", Slug: "org"}}, nil).Once()
	repo.EXPECT().GetBySlugInTeam(mock.Anything, teamA, "local-p").
		Return(&models.Prompt{ID: "local-id", Slug: "local-p", TeamID: teamA}, nil).Once()
	repo.EXPECT().GetBySlugInTeam(mock.Anything, teamB, "shared-p").
		Return(&models.Prompt{ID: "shared-id", Slug: "shared-p", TeamID: teamB}, nil).Once()

	var stored []string
	refRepo.EXPECT().CreateBatch(mock.Anything, mock.Anything).
		Run(func(_ context.Context, refs []models.PromptReference) {
			for _, r := range refs {
				assert.Equal(t, "prompt-a", r.PromptID)
				stored = append(stored, r.ReferencedPromptID)
			}
		}).Return(nil).Once()

	err := svc.updatePromptReferences(context.Background(), teamA, "prompt-a",
		"@prompt:local-p @prompt:org/shared-p @prompt:unshared/nope @prompt:org/shared-p")

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"local-id", "shared-id"}, stored)
}

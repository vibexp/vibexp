package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// MockEmailService is a mock implementation of EmailServiceInterface for testing
type MockEmailService struct {
	mock.Mock
}

func (m *MockEmailService) SendOrganizationInvitation(
	ctx context.Context, invitation *models.OrganizationInvitation,
	organizationName, inviterName string, teamNames []string,
) error {
	return m.Called(ctx, invitation, organizationName, inviterName, teamNames).Error(0)
}

func (m *MockEmailService) SendSupportRequest(
	ctx context.Context, userName, userEmail string, req *models.SupportRequest,
) error {
	args := m.Called(ctx, userName, userEmail, req)
	return args.Error(0)
}

func (m *MockEmailService) SendNotificationEmail(
	ctx context.Context, teamID, to, subject, htmlBody string,
) error {
	args := m.Called(ctx, teamID, to, subject, htmlBody)
	return args.Error(0)
}

func (m *MockEmailService) SendOrganizationNotificationEmail(
	ctx context.Context, organizationID, to, subject, htmlBody string,
) error {
	args := m.Called(ctx, organizationID, to, subject, htmlBody)
	return args.Error(0)
}

func TestNormalizeInvitees(t *testing.T) {
	assert.Equal(t, []string{"a@x.test", "b@x.test"},
		normalizeInvitees([]string{" A@x.test", "b@X.test", "a@x.test ", "  ", ""}))
	assert.Empty(t, normalizeInvitees(nil))
}

// resolveInviterCase describes one scenario for the inviterDisplayName
// helper test below.
type resolveInviterCase struct {
	name     string
	user     *models.User
	userErr  error
	expected string
}

// resolveInviterCases enumerates the full fallback chain for the helper.
func resolveInviterCases(userID string) []resolveInviterCase {
	return []resolveInviterCase{
		{"uses Name when set",
			&models.User{ID: userID, Name: "Jane Doe", Email: "jane@example.com"}, nil, "Jane Doe"},
		{"trims whitespace from Name",
			&models.User{ID: userID, Name: "  Bob  ", Email: "bob@example.com"}, nil, "Bob"},
		{"falls back to email local-part when Name is empty",
			&models.User{ID: userID, Name: "", Email: "alice@example.com"}, nil, "alice"},
		{"falls back to email local-part when Name is whitespace",
			&models.User{ID: userID, Name: "   ", Email: "carol@example.com"}, nil, "carol"},
		{"falls back to constant when both Name and Email are empty",
			&models.User{ID: userID, Name: "", Email: ""}, nil, "A teammate"},
		{"falls back to constant when Email has no @",
			&models.User{ID: userID, Name: "", Email: "no-at-sign"}, nil, "A teammate"},
		{"falls back to constant when lookup fails",
			nil, errors.New("database unavailable"), "A teammate"},
		{"falls back to constant when lookup returns nil user without error",
			nil, nil, "A teammate"},
		{"trims whitespace around the email local-part",
			&models.User{ID: userID, Name: "", Email: "  dave@example.com  "}, nil, "dave"},
		{"falls back to constant when email local-part is whitespace-only",
			&models.User{ID: userID, Name: "", Email: "   @example.com"}, nil, "A teammate"},
	}
}

func TestInviterDisplayName(t *testing.T) {
	ctx := context.Background()
	const userID = "user-uuid-abc"

	for _, tc := range resolveInviterCases(userID) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			users := mocks.NewMockUserRepository(t)
			users.On("GetByID", ctx, userID).Return(tc.user, tc.userErr)
			logger, _ := logtest.New()

			got := inviterDisplayName(ctx, users, logger, userID)

			assert.Equal(t, tc.expected, got)
			assert.NotEqual(t, userID, got, "must never return the raw user ID")
		})
	}
}

// TestPersonalWorkspaceError_ErrorMessage tests the error message format
func TestPersonalWorkspaceError_ErrorMessage(t *testing.T) {
	err := NewPersonalWorkspaceError("team-123")
	assert.Equal(t, "team-123", err.TeamID)
	expectedMessage := "cannot invite members to personal workspace - " +
		"upgrade to a team plan to enable collaboration"
	assert.Equal(t, expectedMessage, err.Error())
}

// Registering through an invitation accepts it: the new account is the actor.
func TestInvitationAudit_AcceptedByRegistration(t *testing.T) {
	f := newInvRegFixture(t, passwordLoginOn)
	events := &auditEvents{}
	f.svc.deps.Audit = events
	f.pending()
	f.noAccount()
	f.users.On("CreateWithCredential", mock.Anything, mock.Anything, invRegHash).
		Run(func(args mock.Arguments) { args.Get(1).(*models.User).ID = "user-new" }).Return(nil).Once()
	f.users.On("GetByID", mock.Anything, "user-new").Return(&models.User{ID: "user-new", Email: invRegEmail}, nil)
	f.accepts(nil)

	result, err := f.svc.Register(context.Background(), invRegToken, invRegPhrase, "Grace")

	require.NoError(t, err)
	require.True(t, result.InvitationAccepted)
	e := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationInviteAccepted, e.Operation)
	assert.Equal(t, "user-new", *e.Actor.UserID)
	doc, err := json.Marshal(e)
	require.NoError(t, err)
	assert.NotContains(t, string(doc), invRegToken)
}

func TestInvitationAudit_RegistrationThatCouldNotJoinRecordsNothing(t *testing.T) {
	f := newInvRegFixture(t, passwordLoginOn)
	events := &auditEvents{}
	f.svc.deps.Audit = events
	f.pending()
	f.noAccount()
	f.users.On("CreateWithCredential", mock.Anything, mock.Anything, invRegHash).
		Run(func(args mock.Arguments) { args.Get(1).(*models.User).ID = "user-new" }).Return(nil).Once()
	f.users.On("GetByID", mock.Anything, "user-new").Return(&models.User{ID: "user-new", Email: invRegEmail}, nil)
	f.accepts(assert.AnError)

	result, err := f.svc.Register(context.Background(), invRegToken, invRegPhrase, "Grace")

	require.NoError(t, err)
	assert.False(t, result.InvitationAccepted)
	assert.Empty(t, events.got)
}

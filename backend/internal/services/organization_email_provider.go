package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// OrganizationEmailProviderServiceInterface manages the email provider an
// organization sends its own mail through and its teams inherit (#1758).
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize. None returns the
// credential. An invalid configuration is a *TeamEmailProviderValidationError.
type OrganizationEmailProviderServiceInterface interface {
	// Get returns the provider and where the organization's mail comes from. An
	// organization without a provider is not an error.
	Get(ctx context.Context, userID, organizationID string) (*models.OrganizationEmailProviderView, error)
	// Upsert creates or replaces the provider. An omitted secret keeps the
	// stored one, which is a validation error when the provider type, the server
	// or the account changes.
	Upsert(ctx context.Context, userID, organizationID string, req models.UpsertTeamEmailProviderRequest,
	) (*models.OrganizationEmailProviderView, error)
	// Delete removes the provider, so the instance's applies. It is a no-op when
	// there is none.
	Delete(ctx context.Context, userID, organizationID string) error
	// Test sends a test message to the acting user's own address with the
	// configuration in req, which is not stored. Without a secret it uses the
	// stored one, under the rule of Upsert. A failed delivery is a result, not
	// an error.
	Test(ctx context.Context, userID, organizationID string, req models.UpsertTeamEmailProviderRequest,
	) (*models.TeamEmailProviderTestResult, error)
	// CopyFromTeam copies a shared team's email provider (all settings,
	// including SMTP TLS mode, and its stored credential) to the organization
	// without re-entering the secret (#1997).
	CopyFromTeam(ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
	) (*models.OrganizationEmailProviderView, error)
}

// OrganizationEmailProviderService implements
// OrganizationEmailProviderServiceInterface.
type OrganizationEmailProviderService struct {
	repo         repositories.OrganizationEmailProviderRepository
	teamRepo     repositories.TeamEmailProviderRepository
	teams        repositories.TeamRepository
	instanceRepo repositories.InstanceEmailProviderRepository
	authz        OrganizationAuthorizationServiceInterface
	audit        audit.Recorder
	logger       *slog.Logger
	// core lends the parts that do not depend on the owner: encryption, the
	// SSRF guard and the test send. Its team operations are never called.
	core *TeamEmailProviderService
}

var _ OrganizationEmailProviderServiceInterface = (*OrganizationEmailProviderService)(nil)

// OrganizationEmailProviderServiceDeps groups the dependencies of the service.
// Wire fills it via wire.Struct. A nil AuditRecorder audits nothing.
type OrganizationEmailProviderServiceDeps struct {
	Repo          repositories.OrganizationEmailProviderRepository
	TeamRepo      repositories.TeamEmailProviderRepository
	Teams         repositories.TeamRepository
	InstanceRepo  repositories.InstanceEmailProviderRepository
	UserRepo      repositories.UserRepository
	Enc           EncryptionServiceInterface
	Config        *config.Config
	Authz         OrganizationAuthorizationServiceInterface
	AuditRecorder audit.Recorder
	Logger        *slog.Logger
}

// NewOrganizationEmailProviderService creates the service.
func NewOrganizationEmailProviderService(
	deps OrganizationEmailProviderServiceDeps,
) *OrganizationEmailProviderService {
	return &OrganizationEmailProviderService{
		repo:         deps.Repo,
		teamRepo:     deps.TeamRepo,
		teams:        deps.Teams,
		instanceRepo: deps.InstanceRepo,
		authz:        deps.Authz,
		audit:        deps.AuditRecorder,
		logger:       deps.Logger,
		core: &TeamEmailProviderService{
			userRepo: deps.UserRepo, enc: deps.Enc, guard: ssrfGuardForConfig(deps.Config), logger: deps.Logger,
		},
	}
}

func (s *OrganizationEmailProviderService) authorize(ctx context.Context, userID, organizationID string) error {
	return s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate)
}

// Get implements OrganizationEmailProviderServiceInterface.
func (s *OrganizationEmailProviderService) Get(
	ctx context.Context, userID, organizationID string,
) (*models.OrganizationEmailProviderView, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	row, err := organizationEmailRow(ctx, s.repo, organizationID)
	if err != nil {
		return nil, err
	}
	if row != nil {
		return organizationEmailView(row), nil
	}
	instance, err := s.instanceRepo.Get(ctx)
	if err != nil && !errors.Is(err, repositories.ErrInstanceEmailProviderNotFound) {
		return nil, fmt.Errorf("failed to read the instance email provider: %w", err)
	}
	return &models.OrganizationEmailProviderView{EffectiveFromAddress: InstanceFromAddress(instance)}, nil
}

func organizationEmailView(row *models.OrganizationEmailProvider) *models.OrganizationEmailProviderView {
	return &models.OrganizationEmailProviderView{
		Provider:             row,
		Settings:             settingsUnionFromStored(row.ProviderType, row.Settings),
		EffectiveFromAddress: row.FromAddress,
	}
}

// Upsert implements OrganizationEmailProviderServiceInterface.
func (s *OrganizationEmailProviderService) Upsert(
	ctx context.Context, userID, organizationID string, req models.UpsertTeamEmailProviderRequest,
) (*models.OrganizationEmailProviderView, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	existing, storedSecret, err := s.validated(ctx, organizationID, req)
	if err != nil {
		return nil, err
	}
	if err = s.core.guardRequestDestinations(ctx, req); err != nil {
		return nil, err
	}
	secretEncrypted, err := s.core.resolveSecret(req, storedSecret)
	if err != nil {
		return nil, err
	}
	settings, err := marshalProviderSettings(req)
	if err != nil {
		return nil, err
	}

	row := &models.OrganizationEmailProvider{
		OrganizationID:  organizationID,
		ProviderType:    normalizeProviderType(req.ProviderType),
		Settings:        settings,
		SecretEncrypted: secretEncrypted,
		FromAddress:     strings.TrimSpace(req.FromAddress),
		FromName:        trimOptional(req.FromName),
		ReplyTo:         trimOptional(req.ReplyTo),
	}
	if err = s.repo.Upsert(ctx, row); err != nil {
		return nil, err
	}

	change := teamSettingsChange{
		ActorID: userID, Action: teamSettingsActionUpdate, After: organizationEmailAuditValues(row),
	}
	if existing != nil {
		change.Before = organizationEmailAuditValues(existing)
	}
	if req.Secret != nil {
		change.Withheld = []string{emailFieldSecret}
	}
	s.record(ctx, organizationID, change)
	return organizationEmailView(row), nil
}

// validated checks req against the stored provider and returns both that
// provider, nil when there is none, and its encrypted secret.
func (s *OrganizationEmailProviderService) validated(
	ctx context.Context, organizationID string, req models.UpsertTeamEmailProviderRequest,
) (existing *models.OrganizationEmailProvider, storedSecret string, err error) {
	existing, err = organizationEmailRow(ctx, s.repo, organizationID)
	if err != nil {
		return nil, "", err
	}
	if err := validateUpsertRequest(req, existing == nil); err != nil {
		return nil, "", err
	}
	if existing == nil {
		return nil, "", nil
	}
	if err := requireSecretForNewDestination(existing.ProviderType, existing.Settings, req); err != nil {
		return nil, "", err
	}
	return existing, existing.SecretEncrypted, nil
}

// Delete implements OrganizationEmailProviderServiceInterface.
func (s *OrganizationEmailProviderService) Delete(ctx context.Context, userID, organizationID string) error {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	// The old values are for the audit event only, so a failed read must not
	// block the delete.
	var before map[string]any
	existing, err := organizationEmailRow(ctx, s.repo, organizationID)
	switch {
	case err != nil:
		s.logger.WarnContext(ctx, "reading the organization email provider for the audit log",
			"organization_id", organizationID, "error", err)
	case existing != nil:
		before = organizationEmailAuditValues(existing)
	}
	err = s.repo.Delete(ctx, organizationID)
	if errors.Is(err, repositories.ErrOrganizationEmailProviderNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	s.record(ctx, organizationID, teamSettingsChange{
		ActorID: userID, Action: teamSettingsActionDelete, Before: before,
	})
	return nil
}

// Test implements OrganizationEmailProviderServiceInterface.
func (s *OrganizationEmailProviderService) Test(
	ctx context.Context, userID, organizationID string, req models.UpsertTeamEmailProviderRequest,
) (*models.TeamEmailProviderTestResult, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	_, storedSecret, err := s.validated(ctx, organizationID, req)
	if err != nil {
		return nil, err
	}
	secret := derefOrEmpty(req.Secret)
	if req.Secret == nil {
		if secret, err = s.core.decrypt(storedSecret); err != nil {
			return nil, fmt.Errorf("failed to decrypt the organization email provider secret: %w", err)
		}
	}
	return s.core.sendTest(ctx, userID, "organization email provider test", req, secret)
}

func (s *OrganizationEmailProviderService) record(
	ctx context.Context, organizationID string, change teamSettingsChange,
) {
	change.Surface = teamSettingsSurfaceEmailProvider
	recordOrganizationSettingsChange(
		ctx, s.audit, organizationID, teamSettingsSurfaceLabels[teamSettingsSurfaceEmailProvider], change)
}

// organizationEmailAuditValues never reads the credential.
func organizationEmailAuditValues(row *models.OrganizationEmailProvider) map[string]any {
	return storedEmailAuditValues(row.ProviderType, row.Settings, *row.Identity())
}

// CopyFromTeam implements OrganizationEmailProviderServiceInterface (#1997).
func (s *OrganizationEmailProviderService) CopyFromTeam(
	ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
) (*models.OrganizationEmailProviderView, error) {
	sourceTeam, err := resolveCopySourceTeam(ctx, s.authz, s.teams, userID, organizationID, input.SourceTeamID)
	if err != nil {
		return nil, err
	}
	src, err := s.teamRepo.GetByTeamID(ctx, sourceTeam.ID)
	if errors.Is(err, repositories.ErrTeamEmailProviderNotFound) || (err == nil && src == nil) {
		return nil, &SourceTeamSettingNotFoundError{Setting: "email provider"}
	}
	if err != nil {
		return nil, fmt.Errorf("read source team email provider: %w", err)
	}
	existing, err := organizationEmailRow(ctx, s.repo, organizationID)
	if err != nil {
		return nil, err
	}
	if err = requireReplaceIfExists(existing != nil, input.Replace, "email provider"); err != nil {
		return nil, err
	}
	secretEncrypted, err := s.reencryptEmailSecret(src.SecretEncrypted)
	if err != nil {
		return nil, err
	}
	settings := json.RawMessage(bytes.Clone(src.Settings))
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	row := &models.OrganizationEmailProvider{
		OrganizationID:  organizationID,
		ProviderType:    src.ProviderType,
		Settings:        settings,
		SecretEncrypted: secretEncrypted,
		FromAddress:     src.FromAddress,
		FromName:        cloneStringPtr(src.FromName),
		ReplyTo:         cloneStringPtr(src.ReplyTo),
	}
	if err = s.repo.Upsert(ctx, row); err != nil {
		return nil, err
	}
	s.recordCopyAudit(ctx, userID, organizationID, sourceTeam, existing, row)
	return organizationEmailView(row), nil
}

func (s *OrganizationEmailProviderService) recordCopyAudit(
	ctx context.Context, userID, organizationID string, sourceTeam *models.Team,
	existing, row *models.OrganizationEmailProvider,
) {
	var before map[string]any
	if existing != nil {
		before = organizationEmailAuditValues(existing)
	}
	var withheld []string
	if row.SecretEncrypted != "" {
		withheld = []string{emailFieldSecret}
	}
	recordOrganizationSettingsCopy(ctx, s.audit, organizationSettingsCopyAudit{
		OrganizationID: organizationID,
		ActorID:        userID,
		Surface:        teamSettingsSurfaceEmailProvider,
		SourceTeam:     sourceTeam,
		Replaced:       existing != nil,
		Before:         before,
		After:          organizationEmailAuditValues(row),
		Withheld:       withheld,
	})
}

func (s *OrganizationEmailProviderService) reencryptEmailSecret(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	plain, err := s.core.decrypt(ciphertext)
	if err != nil {
		return "", fmt.Errorf("decrypt source email provider secret: %w", err)
	}
	sealed, err := s.core.encrypt(plain)
	if err != nil {
		return "", fmt.Errorf("encrypt copied email provider secret: %w", err)
	}
	return sealed, nil
}

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/external/implementations"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Supported team email provider types. These are the same values
// implementations.NewEmailProvider accepts.
const (
	EmailProviderTypeSMTP     = "smtp"
	EmailProviderTypeMailgun  = "mailgun"
	EmailProviderTypePostmark = "postmark"
	EmailProviderTypeSendGrid = "sendgrid"
)

// Fields of an email provider configuration, as validation errors and audit
// events name them.
const (
	emailFieldSecret       = "secret"
	emailFieldProviderType = "provider_type"
	emailFieldFromAddress  = "from_address"
	emailFieldReplyTo      = "reply_to"
)

// testEmailSubject and testEmailBody are the fixed content of a test send. The
// caller supplies no message content, so the endpoint cannot be used to send
// arbitrary mail.
const (
	testEmailSubject  = "VibeXP test email"
	testEmailBodyText = "This is a test email from VibeXP confirming that your " +
		"email provider is configured correctly."
	testEmailBodyHTML = "<p>This is a test email from VibeXP confirming that your " +
		"email provider is configured correctly.</p>"
)

// TeamEmailProviderService owns validation, encryption and authorization for a
// team's own outbound email provider (#502, epic #499).
type TeamEmailProviderService struct {
	repo repositories.TeamEmailProviderRepository
	// instanceRepo supplies the instance fallback identity reported by
	// GetEffective for a team with no row of its own.
	instanceRepo repositories.InstanceEmailProviderRepository
	// orgRepo and overrides are the organization between the two (#1758).
	orgRepo   repositories.OrganizationEmailProviderRepository
	overrides TeamOverrideChecker
	userRepo  repositories.UserRepository
	enc       EncryptionServiceInterface
	// guard bounds every destination built from team-supplied input (an SMTP host
	// or a Mailgun base URL), so configuring a provider cannot be used to probe
	// the deployment's internal network (#464).
	guard *ssrfGuard
	// authz gates the mutating operations: a provider row holds an encrypted
	// credential and decides what address the team's mail comes from.
	authz  AuthorizationServiceInterface
	logger *slog.Logger
	teamSettingsAuditor
}

// Ensure TeamEmailProviderService implements TeamEmailProviderServiceInterface
var _ TeamEmailProviderServiceInterface = (*TeamEmailProviderService)(nil)

// TeamEmailProviderServiceDeps groups the dependencies injected into
// TeamEmailProviderService. Wire fills it via wire.Struct.
type TeamEmailProviderServiceDeps struct {
	Repo         repositories.TeamEmailProviderRepository
	InstanceRepo repositories.InstanceEmailProviderRepository
	OrgRepo      repositories.OrganizationEmailProviderRepository
	Overrides    TeamOverrideChecker
	UserRepo     repositories.UserRepository
	Enc          EncryptionServiceInterface
	Config       *config.Config
	Authz        AuthorizationServiceInterface
	Logger       *slog.Logger
	// AuditRecorder, when set, records provider changes in the instance audit
	// log (#1520).
	AuditRecorder audit.Recorder
}

// NewTeamEmailProviderService creates a new TeamEmailProviderService.
func NewTeamEmailProviderService(deps TeamEmailProviderServiceDeps) *TeamEmailProviderService {
	return &TeamEmailProviderService{
		repo:                deps.Repo,
		instanceRepo:        deps.InstanceRepo,
		orgRepo:             deps.OrgRepo,
		overrides:           deps.Overrides,
		userRepo:            deps.UserRepo,
		enc:                 deps.Enc,
		guard:               ssrfGuardForConfig(deps.Config),
		authz:               deps.Authz,
		logger:              deps.Logger,
		teamSettingsAuditor: teamSettingsAuditor{recorder: deps.AuditRecorder},
	}
}

// authorizeMutation gates upsert/delete/test. A nil authz service is a wiring
// bug — fail closed rather than allow.
func (s *TeamEmailProviderService) authorizeMutation(ctx context.Context, userID, teamID string) error {
	if s.authz == nil {
		return fmt.Errorf("%w: authorization service is not configured", ErrPermissionDenied)
	}
	return s.authz.Can(ctx, userID, teamID, authz.TeamUpdate)
}

// authorizeOverride gates upsert and test, but not delete: a team may always
// remove its own provider. It needs the caller's permission and, on top, an
// organization that lets its teams override the email settings.
func (s *TeamEmailProviderService) authorizeOverride(ctx context.Context, userID, teamID string) error {
	if err := s.authorizeMutation(ctx, userID, teamID); err != nil {
		return err
	}
	if s.overrides == nil {
		return errTeamOverridesNotConfigured
	}
	return s.overrides.AuthorizeTeamWrite(ctx, teamID, models.OrganizationSettingGroupEmail)
}

// encrypt delegates to the shared, fail-closed EncryptionService, preserving the
// empty-string passthrough (the shared service rejects empty input).
func (s *TeamEmailProviderService) encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if s.enc == nil {
		return "", ErrEncryptionUnavailable
	}
	return s.enc.Encrypt(plaintext)
}

func (s *TeamEmailProviderService) decrypt(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	if s.enc == nil {
		return "", ErrEncryptionUnavailable
	}
	return s.enc.Decrypt(ciphertext)
}

// Get returns the team's provider. Membership is enforced by middleware; reading
// which provider a team uses is not privileged (the secret never leaves the
// server), so there is no role gate here.
func (s *TeamEmailProviderService) Get(
	ctx context.Context, _ /*userID*/, teamID string,
) (*models.TeamEmailProvider, error) {
	return s.repo.GetByTeamID(ctx, teamID)
}

// GetEffective reports the configuration actually in force for a team: its own
// provider when it has one it may use, else its organization's, else the
// instance's.
//
// It never reports "not found" — a team without a row is inheriting a provider,
// which is a valid state the caller needs described, not an absence. It also
// deliberately does NOT construct a provider: a stored row that cannot be built
// must still be readable, or an admin could not see the configuration they need
// to fix. For the same reason a team row that is not in effect, because the
// organization stopped allowing overrides, is still described; Source and
// EffectiveFromAddress say what really sends.
func (s *TeamEmailProviderService) GetEffective(
	ctx context.Context, userID, teamID string,
) (*models.TeamEmailProviderEffective, error) {
	provider, err := s.Get(ctx, userID, teamID)
	if err != nil && !errors.Is(err, repositories.ErrTeamEmailProviderNotFound) {
		return nil, err
	}
	scope, organization, err := s.inherited(ctx, teamID)
	if err != nil {
		return nil, err
	}
	allowed := scope.Policy.Allows(models.OrganizationSettingGroupEmail)

	effective := &models.TeamEmailProviderEffective{}
	if provider != nil {
		effective = models.NewTeamEmailProviderEffectiveTeam(provider, teamSettingsUnion(provider))
	}
	effective.TeamOverrideAllowed = allowed
	if organization != nil {
		effective.OrganizationDefaults = organization.Identity()
	}

	source := emailSettingSource(allowed, provider != nil, organization != nil)
	effective.Source = string(source)
	switch source {
	case models.SettingSourceTeam:
	case models.SettingSourceOrganization:
		effective.EffectiveFromAddress = organization.FromAddress
	default:
		// An instance with no row reports an empty from-address: its mail is
		// discarded by the stub.
		row, err := s.instanceRepo.Get(ctx)
		if err != nil && !errors.Is(err, repositories.ErrInstanceEmailProviderNotFound) {
			return nil, fmt.Errorf("failed to read the instance email provider: %w", err)
		}
		effective.EffectiveFromAddress = InstanceFromAddress(row)
	}
	return effective, nil
}

// inherited reads what the team's organization decides for it: the override
// policy, and the organization's provider, nil when it has none.
func (s *TeamEmailProviderService) inherited(
	ctx context.Context, teamID string,
) (scope *models.OrganizationTeamOverridePolicy, organization *models.OrganizationEmailProvider, err error) {
	if s.overrides == nil {
		return nil, nil, errTeamOverridesNotConfigured
	}
	scope, err = s.overrides.ForTeam(ctx, teamID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve the team override policy: %w", err)
	}
	organization, err = organizationEmailRow(ctx, s.orgRepo, scope.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	return scope, organization, nil
}

// teamSettingsUnion lifts the row's stored settings block into the per-type union
// the API exposes, so a GET response is shaped exactly like the PUT body that
// produced it and can be fed straight back.
//
// The stored blob holds only the inner block (the provider type is a separate
// column), so returning it as-is would document `settings.mailgun.domain` and
// serve `settings.domain`. A blob that will not decode yields nil rather than an
// error: the rest of the configuration must stay readable by the admin who has to
// repair it.
func teamSettingsUnion(provider *models.TeamEmailProvider) *models.TeamEmailProviderSettings {
	return settingsUnionFromStored(provider.ProviderType, provider.Settings)
}

// settingsUnionFromStored is teamSettingsUnion for any stored configuration,
// team, organization or instance.
func settingsUnionFromStored(providerType string, settings json.RawMessage) *models.TeamEmailProviderSettings {
	if len(settings) == 0 {
		return nil
	}

	union := &models.TeamEmailProviderSettings{}
	switch normalizeProviderType(providerType) {
	case EmailProviderTypeSMTP:
		var block models.SMTPProviderSettings
		if json.Unmarshal(settings, &block) != nil {
			return nil
		}
		union.SMTP = &block
	case EmailProviderTypeMailgun:
		var block models.MailgunProviderSettings
		if json.Unmarshal(settings, &block) != nil {
			return nil
		}
		union.Mailgun = &block
	case EmailProviderTypePostmark:
		var block models.PostmarkProviderSettings
		if json.Unmarshal(settings, &block) != nil {
			return nil
		}
		union.Postmark = &block
	default:
		// SendGrid (and anything unrecognised) has no non-secret settings.
		return nil
	}

	return union
}

// Upsert validates, encrypts and stores the team's provider, and returns the
// configuration in force after it.
//
// Order matters: authorize, then validate, then SSRF-check, and only then touch
// the repository — so a denied or malformed request never reaches storage and a
// disallowed destination is rejected before anything is persisted.
func (s *TeamEmailProviderService) Upsert(
	ctx context.Context, userID, teamID string, req models.UpsertTeamEmailProviderRequest,
) (*models.TeamEmailProviderEffective, error) {
	if err := s.authorizeOverride(ctx, userID, teamID); err != nil {
		return nil, err
	}

	existing, err := s.repo.GetByTeamID(ctx, teamID)
	if err != nil && !errors.Is(err, repositories.ErrTeamEmailProviderNotFound) {
		return nil, err
	}
	if verr := validateUpsertRequest(req, existing == nil); verr != nil {
		return nil, verr
	}
	storedSecret := ""
	if existing != nil {
		storedSecret = existing.SecretEncrypted
		if verr := requireSecretForNewDestination(existing.ProviderType, existing.Settings, req); verr != nil {
			return nil, verr
		}
	}

	if guardErr := s.guardRequestDestinations(ctx, req); guardErr != nil {
		return nil, guardErr
	}

	secretEncrypted, err := s.resolveSecret(req, storedSecret)
	if err != nil {
		return nil, err
	}

	settings, err := marshalProviderSettings(req)
	if err != nil {
		return nil, err
	}

	// Read before the write, so that a failed read cannot report a stored
	// change as failed.
	scope, organization, err := s.inherited(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if !scope.Policy.Allows(models.OrganizationSettingGroupEmail) {
		// The policy changed since the check above.
		return nil, &TeamOverrideRefusedError{
			Group: models.OrganizationSettingGroupEmail, OrganizationID: scope.OrganizationID,
		}
	}

	provider := &models.TeamEmailProvider{
		TeamID:          teamID,
		UserID:          &userID,
		ProviderType:    normalizeProviderType(req.ProviderType),
		Settings:        settings,
		SecretEncrypted: secretEncrypted,
		FromAddress:     strings.TrimSpace(req.FromAddress),
		FromName:        trimOptional(req.FromName),
		ReplyTo:         trimOptional(req.ReplyTo),
	}

	if err := s.repo.Upsert(ctx, provider); err != nil {
		return nil, err
	}
	change := teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceEmailProvider, Action: teamSettingsActionUpdate,
		After: emailProviderAuditValues(provider),
	}
	if existing != nil {
		change.Before = emailProviderAuditValues(existing)
	}
	if req.Secret != nil {
		change.Withheld = []string{emailFieldSecret}
	}
	s.record(ctx, change)

	effective := models.NewTeamEmailProviderEffectiveTeam(provider, teamSettingsUnion(provider))
	effective.TeamOverrideAllowed = true
	if organization != nil {
		effective.OrganizationDefaults = organization.Identity()
	}
	return effective, nil
}

// Delete removes the team's provider, reverting it to the inherited one. It works
// whether or not the organization lets teams override the email settings.
func (s *TeamEmailProviderService) Delete(ctx context.Context, userID, teamID string) error {
	if err := s.authorizeMutation(ctx, userID, teamID); err != nil {
		return err
	}
	var before map[string]any
	if s.enabled() {
		// Old values for the audit event only; a failed read must not block
		// the delete.
		existing, err := s.repo.GetByTeamID(ctx, teamID)
		switch {
		case err != nil && !errors.Is(err, repositories.ErrTeamEmailProviderNotFound):
			s.logger.WarnContext(ctx, "reading the team email provider for the audit log", "team_id", teamID, "error", err)
		case existing != nil:
			before = emailProviderAuditValues(existing)
		}
	}
	if err := s.repo.Delete(ctx, teamID); err != nil {
		return err
	}
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceEmailProvider, Action: teamSettingsActionDelete,
		Before: before,
	})
	return nil
}

// emailProviderAuditValues is the audited field allowlist of a team email
// provider: the type, the sender identity and the non-secret settings of its
// type. The credential (SecretEncrypted) is never read here.
func emailProviderAuditValues(provider *models.TeamEmailProvider) map[string]any {
	return storedEmailAuditValues(provider.ProviderType, provider.Settings, models.EmailSenderIdentity{
		FromAddress: provider.FromAddress, FromName: provider.FromName, ReplyTo: provider.ReplyTo,
	})
}

// storedEmailAuditValues is emailProviderAuditValues for any stored
// configuration, team or organization.
func storedEmailAuditValues(
	providerType string, settings json.RawMessage, sender models.EmailSenderIdentity,
) map[string]any {
	values := map[string]any{
		emailFieldProviderType: providerType,
		emailFieldFromAddress:  sender.FromAddress,
		"from_name":            optionalAuditString(sender.FromName),
		emailFieldReplyTo:      optionalAuditString(sender.ReplyTo),
	}
	union := settingsUnionFromStored(providerType, settings)
	switch {
	case union == nil:
	case union.SMTP != nil:
		values["host"], values["port"], values["username"] = union.SMTP.Host, union.SMTP.Port, union.SMTP.Username
		// The effective mode, so spelling out the default is not a change.
		values["tls_mode"] = smtpTLSModeOrDefault(union.SMTP.TLSMode)
	case union.Mailgun != nil:
		values["domain"], values["base_url"] = union.Mailgun.Domain, union.Mailgun.BaseURL
	case union.Postmark != nil:
		values["message_stream"] = union.Postmark.MessageStream
	}
	return values
}

// Test sends a real message using the configuration in the REQUEST, not the
// stored row, so an admin can verify credentials before saving them.
//
// The recipient is always the acting user's own account email — it is never
// caller-supplied — so this cannot be used as an open relay. A delivery failure
// comes back as a result value, not an error: "no, because X" is a successful
// answer to "does this work?".
func (s *TeamEmailProviderService) Test(
	ctx context.Context, userID, teamID string, req models.TestTeamEmailProviderRequest,
) (*models.TeamEmailProviderTestResult, error) {
	if err := s.authorizeOverride(ctx, userID, teamID); err != nil {
		return nil, err
	}

	// A test send must carry a complete configuration: there is no stored row to
	// fall back on, so the secret is always required.
	if verr := validateUpsertRequest(req.UpsertTeamEmailProviderRequest, true); verr != nil {
		return nil, verr
	}

	return s.sendTest(ctx, userID, "team email provider test",
		req.UpsertTeamEmailProviderRequest, derefOrEmpty(req.Secret))
}

// sendTest sends the test message with the validated configuration in req and
// secret to the acting user's own address. what prefixes error messages.
func (s *TeamEmailProviderService) sendTest(
	ctx context.Context, userID, what string, req models.UpsertTeamEmailProviderRequest, secret string,
) (*models.TeamEmailProviderTestResult, error) {
	if err := s.guardRequestDestinations(ctx, req); err != nil {
		return nil, err
	}

	recipient, err := actingUserEmail(ctx, s.userRepo, userID, what)
	if err != nil {
		return nil, err
	}

	provider, err := implementations.NewEmailProvider(providerSpecFromRequest(req, secret), s.logger)
	if err != nil {
		return testConfigInvalid(recipient, err), nil
	}

	return sendTestMessage(ctx, provider, testSenderFromRequest(req), recipient), nil
}

// testConfigInvalid is the test result for a configuration that could not
// build a provider: nothing was dialled.
func testConfigInvalid(recipient string, err error) *models.TeamEmailProviderTestResult {
	return &models.TeamEmailProviderTestResult{
		Success:      false,
		Recipient:    recipient,
		Message:      "The provider could not be configured: " + err.Error(),
		ErrorDetails: models.TeamEmailProviderErrConfigInvalid,
	}
}

// sendTestMessage sends the fixed test message as sender to recipient through
// provider, and reports the outcome as a result value: a delivery failure is an
// answer to "does this work?", not an error.
func sendTestMessage(
	ctx context.Context, provider external.EmailProvider, sender testSender, recipient string,
) *models.TeamEmailProviderTestResult {
	if sendErr := provider.SendEmail(ctx, testMessageFor(sender, recipient)); sendErr != nil {
		return &models.TeamEmailProviderTestResult{
			Success:      false,
			Recipient:    recipient,
			Message:      "Sending failed: " + sendErr.Error(),
			ErrorDetails: models.TeamEmailProviderErrSendFailed,
		}
	}

	return &models.TeamEmailProviderTestResult{
		Success:   true,
		Recipient: recipient,
		Message:   "Test email sent to " + recipient,
	}
}

// testSender is the sender identity a test message is sent as.
type testSender struct {
	FromAddress string
	FromName    string
	ReplyTo     string
}

func testSenderFromRequest(req models.UpsertTeamEmailProviderRequest) testSender {
	return testSender{
		FromAddress: strings.TrimSpace(req.FromAddress),
		FromName:    optionalValue(req.FromName),
		ReplyTo:     optionalValue(req.ReplyTo),
	}
}

// testMessageFor builds the test send as sender, addressed to recipient.
//
// It carries the display name as well as the address, so what an admin
// previews is what real mail will look like — and, like every other send, the
// gomail From field stays a bare address while the name travels beside it.
func testMessageFor(sender testSender, recipient string) *external.OutgoingMessage {
	return &external.OutgoingMessage{
		// Built like every other email, so the preview is sent the way real
		// mail is.
		Message: newEmailMessage(
			sender.FromAddress, recipient, testEmailSubject, sender.ReplyTo, testEmailBodyText, testEmailBodyHTML),
		FromName: sender.FromName,
	}
}

// actingUserEmail resolves the default recipient of a test send: the acting
// user's own account email. For a team test it is the ONLY recipient, which is
// what keeps that endpoint from being a relay. what prefixes error messages.
func actingUserEmail(
	ctx context.Context, userRepo repositories.UserRepository, userID, what string,
) (string, error) {
	if userRepo == nil {
		return "", fmt.Errorf("%s: user repository is not configured", what)
	}
	user, err := userRepo.GetByID(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("%s: failed to resolve the acting user: %w", what, err)
	}
	if user == nil || strings.TrimSpace(user.Email) == "" {
		return "", &TeamEmailProviderValidationError{Fields: []FieldError{{
			Field:   "recipient",
			Message: "your account has no email address to send the test message to",
		}}}
	}
	return user.Email, nil
}

// resolveSecret decides what ciphertext to store: a supplied secret is
// encrypted, an omitted one keeps stored, the ciphertext in place. Validation has
// already rejected the empty string, and an omitted secret on create or for a new
// destination, so an absent secret here always means "keep".
func (s *TeamEmailProviderService) resolveSecret(
	req models.UpsertTeamEmailProviderRequest, stored string,
) (string, error) {
	if req.Secret != nil {
		encrypted, err := s.encrypt(*req.Secret)
		if err != nil {
			return "", fmt.Errorf("failed to encrypt the provider secret: %w", err)
		}
		return encrypted, nil
	}
	return stored, nil
}

// smtpTLSModeOrDefault is the mode an SMTP provider sends with.
func smtpTLSModeOrDefault(mode string) string {
	if mode == "" {
		return implementations.SMTPTLSModeOpportunistic
	}
	return mode
}

// requireSecretForNewDestination rejects a save that would keep the stored
// credential for another destination than it was saved for: that would hand a
// write-only secret to whoever can edit the settings.
func requireSecretForNewDestination(
	providerType string, settings json.RawMessage, req models.UpsertTeamEmailProviderRequest,
) error {
	if req.Secret != nil || sameEmailDestination(providerType, settings, req) {
		return nil
	}
	return &TeamEmailProviderValidationError{Fields: []FieldError{{
		Field:   emailFieldSecret,
		Message: "must be sent again when the provider type, the server or the account changes",
	}}}
}

// guardRequestDestinations rejects a team-supplied destination in a reserved
// range before anything is stored or dialled. Only SMTP and Mailgun carry a
// caller-controlled host; Postmark and SendGrid have fixed vendor endpoints.
func (s *TeamEmailProviderService) guardRequestDestinations(
	ctx context.Context, req models.UpsertTeamEmailProviderRequest,
) error {
	switch normalizeProviderType(req.ProviderType) {
	case EmailProviderTypeSMTP:
		if req.Settings.SMTP == nil {
			return nil
		}
		// validateOutboundHost takes a URL, and an SMTP host is a bare host, so
		// give it a scheme to parse. Only the host is inspected.
		host := strings.TrimSpace(req.Settings.SMTP.Host)
		if err := s.guard.validateOutboundHost(ctx, "smtp://"+host); err != nil {
			return &TeamEmailProviderValidationError{Fields: []FieldError{{
				Field:   "settings.smtp.host",
				Message: "this host is not an allowed destination",
			}}}
		}
	case EmailProviderTypeMailgun:
		if req.Settings.Mailgun == nil || strings.TrimSpace(req.Settings.Mailgun.BaseURL) == "" {
			return nil
		}
		if err := s.guard.validateOutboundHost(ctx, strings.TrimSpace(req.Settings.Mailgun.BaseURL)); err != nil {
			return &TeamEmailProviderValidationError{Fields: []FieldError{{
				Field:   "settings.mailgun.base_url",
				Message: "this URL is not an allowed destination",
			}}}
		}
	}
	return nil
}

// providerSpecFromRequest maps a request onto the config-free ProviderSpec from
// #500. Building a spec and calling the shared factory — rather than
// constructing providers here — is what keeps this code from duplicating the
// factory's four-way switch.
func providerSpecFromRequest(
	req models.UpsertTeamEmailProviderRequest, secret string,
) implementations.ProviderSpec {
	spec := implementations.ProviderSpec{Type: normalizeProviderType(req.ProviderType)}

	switch spec.Type {
	case EmailProviderTypeSMTP:
		if req.Settings.SMTP != nil {
			spec.SMTP = implementations.SMTPSpec{
				Host:     strings.TrimSpace(req.Settings.SMTP.Host),
				Port:     strings.TrimSpace(req.Settings.SMTP.Port),
				Username: req.Settings.SMTP.Username,
				Password: secret,
				TLSMode:  req.Settings.SMTP.TLSMode,
			}
		}
	case EmailProviderTypeMailgun:
		if req.Settings.Mailgun != nil {
			spec.Mailgun = implementations.MailgunSpec{
				BaseURL:    strings.TrimSpace(req.Settings.Mailgun.BaseURL),
				Domain:     strings.TrimSpace(req.Settings.Mailgun.Domain),
				SendingKey: secret,
			}
		}
	case EmailProviderTypePostmark:
		stream := ""
		if req.Settings.Postmark != nil {
			stream = strings.TrimSpace(req.Settings.Postmark.MessageStream)
		}
		spec.Postmark = implementations.PostmarkSpec{ServerToken: secret, MessageStream: stream}
	case EmailProviderTypeSendGrid:
		spec.SendGrid = implementations.SendGridSpec{APIKey: secret}
	}

	return spec
}

// marshalProviderSettings serialises only the block belonging to the request's
// provider type, so a row never carries settings for a provider it does not use.
func marshalProviderSettings(req models.UpsertTeamEmailProviderRequest) (json.RawMessage, error) {
	var payload any
	switch normalizeProviderType(req.ProviderType) {
	case EmailProviderTypeSMTP:
		payload = req.Settings.SMTP
	case EmailProviderTypeMailgun:
		payload = req.Settings.Mailgun
	case EmailProviderTypePostmark:
		if req.Settings.Postmark == nil {
			return json.RawMessage(`{}`), nil
		}
		payload = req.Settings.Postmark
	default:
		// SendGrid has no non-secret settings.
		return json.RawMessage(`{}`), nil
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to encode provider settings: %w", err)
	}
	return encoded, nil
}

func normalizeProviderType(providerType string) string {
	return strings.ToLower(strings.TrimSpace(providerType))
}

func trimOptional(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func optionalValue(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

// validateUpsertRequest checks a request against the rules for its provider
// type. isCreate is true when there is no stored row to inherit a secret from.
func validateUpsertRequest(req models.UpsertTeamEmailProviderRequest, isCreate bool) error {
	var fields []FieldError

	providerType := normalizeProviderType(req.ProviderType)
	validator, supported := emailProviderValidators[providerType]
	if !supported {
		fields = append(fields, FieldError{
			Field: emailFieldProviderType,
			Message: fmt.Sprintf("must be one of %s, %s, %s, %s",
				EmailProviderTypeSMTP, EmailProviderTypeMailgun,
				EmailProviderTypePostmark, EmailProviderTypeSendGrid),
		})
		// Without a known type nothing else can be checked coherently.
		return &TeamEmailProviderValidationError{Fields: fields}
	}

	fields = append(fields, validateSenderIdentity(req)...)
	fields = append(fields, validateSecret(req, isCreate)...)
	fields = append(fields, validateSettingsBlocks(req, providerType)...)
	fields = append(fields, validator(req.Settings)...)

	if len(fields) > 0 {
		return &TeamEmailProviderValidationError{Fields: fields}
	}
	return nil
}

// fieldMsgRequired is the field-validation message for a missing required value.
const fieldMsgRequired = "is required"

// fieldMsgValidEmail is the field-validation message for a malformed address.
const fieldMsgValidEmail = "must be a valid email address"

func validateSenderIdentity(req models.UpsertTeamEmailProviderRequest) []FieldError {
	var fields []FieldError

	from := strings.TrimSpace(req.FromAddress)
	if from == "" {
		fields = append(fields, FieldError{Field: emailFieldFromAddress, Message: fieldMsgRequired})
	} else if _, err := mail.ParseAddress(from); err != nil {
		fields = append(fields, FieldError{Field: emailFieldFromAddress, Message: fieldMsgValidEmail})
	}

	if replyTo := optionalValue(req.ReplyTo); replyTo != "" {
		if _, err := mail.ParseAddress(replyTo); err != nil {
			fields = append(fields, FieldError{Field: emailFieldReplyTo, Message: fieldMsgValidEmail})
		}
	}

	return fields
}

func validateSecret(req models.UpsertTeamEmailProviderRequest, isCreate bool) []FieldError {
	switch {
	case req.Secret == nil && isCreate:
		return []FieldError{{Field: emailFieldSecret, Message: fieldMsgRequired}}
	case req.Secret != nil && strings.TrimSpace(*req.Secret) == "":
		// Explicitly not treated as "clear the secret": a provider with no
		// credential cannot send, and silently disabling a team's mail is worse
		// than rejecting the request.
		return []FieldError{{
			Field:   emailFieldSecret,
			Message: "cannot be empty; omit the field to keep the stored secret",
		}}
	default:
		return nil
	}
}

// validateSettingsBlocks rejects settings belonging to a provider type other
// than the one named, so a mismatched body is a validation error rather than a
// field that is silently dropped.
func validateSettingsBlocks(req models.UpsertTeamEmailProviderRequest, providerType string) []FieldError {
	// A slice, not a map: field errors reach the API response, so their order
	// must not vary between identical requests.
	blocks := []struct {
		providerType string
		present      bool
	}{
		{EmailProviderTypeSMTP, req.Settings.SMTP != nil},
		{EmailProviderTypeMailgun, req.Settings.Mailgun != nil},
		{EmailProviderTypePostmark, req.Settings.Postmark != nil},
	}

	var fields []FieldError
	for _, block := range blocks {
		if block.present && block.providerType != providerType {
			fields = append(fields, FieldError{
				Field:   "settings." + block.providerType,
				Message: fmt.Sprintf("must not be set when provider_type is %q", providerType),
			})
		}
	}
	return fields
}

// emailProviderValidators holds one validator per provider type, so the four
// heterogeneous config shapes are checked without a single sprawling switch.
var emailProviderValidators = map[string]func(models.TeamEmailProviderSettings) []FieldError{
	EmailProviderTypeSMTP:     validateSMTPSettings,
	EmailProviderTypeMailgun:  validateMailgunSettings,
	EmailProviderTypePostmark: validatePostmarkSettings,
	EmailProviderTypeSendGrid: validateSendGridSettings,
}

func validateSMTPSettings(settings models.TeamEmailProviderSettings) []FieldError {
	if settings.SMTP == nil {
		return []FieldError{{Field: "settings.smtp", Message: "is required when provider_type is smtp"}}
	}

	var fields []FieldError
	if strings.TrimSpace(settings.SMTP.Host) == "" {
		fields = append(fields, FieldError{Field: "settings.smtp.host", Message: fieldMsgRequired})
	}
	// NewSMTPEmailProvider refuses an unknown mode too; checking here turns
	// that into a field error, and keeps a typo from being stored (#1602).
	if !implementations.ValidSMTPTLSMode(settings.SMTP.TLSMode) {
		fields = append(fields, FieldError{
			Field:   "settings.smtp.tls_mode",
			Message: "must be one of opportunistic, starttls or implicit",
		})
	}

	port := strings.TrimSpace(settings.SMTP.Port)
	if port == "" {
		fields = append(fields, FieldError{Field: "settings.smtp.port", Message: fieldMsgRequired})
		return fields
	}

	// The provider parses the port with strconv.Atoi at construction time;
	// rejecting it here turns an opaque startup error into a field error.
	if parsed, err := strconv.Atoi(port); err != nil || parsed < 1 || parsed > 65535 {
		fields = append(fields, FieldError{
			Field:   "settings.smtp.port",
			Message: "must be a number between 1 and 65535",
		})
	}

	return fields
}

func validateMailgunSettings(settings models.TeamEmailProviderSettings) []FieldError {
	if settings.Mailgun == nil {
		return []FieldError{{Field: "settings.mailgun", Message: "is required when provider_type is mailgun"}}
	}

	var fields []FieldError
	domain := strings.TrimSpace(settings.Mailgun.Domain)
	switch {
	case domain == "":
		fields = append(fields, FieldError{Field: "settings.mailgun.domain", Message: fieldMsgRequired})
	case strings.Contains(domain, "://") || strings.HasSuffix(domain, "/"):
		// Mirrors NewMailgunEmailProvider's check so the caller gets a field
		// error instead of a construction failure.
		fields = append(fields, FieldError{
			Field:   "settings.mailgun.domain",
			Message: "must be a bare domain (e.g. mg.example.com), not a URL",
		})
	}

	return fields
}

// validatePostmarkSettings has nothing required: the server token is the secret
// and the message stream is optional.
func validatePostmarkSettings(models.TeamEmailProviderSettings) []FieldError { return nil }

// validateSendGridSettings has nothing to check: SendGrid's only configuration
// is its API key, which is the secret.
func validateSendGridSettings(models.TeamEmailProviderSettings) []FieldError { return nil }

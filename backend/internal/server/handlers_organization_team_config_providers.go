package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Read-only team configuration for an organization's administrators, part 2
// (#1141): the credential-bearing sections — model and embedding providers, the
// email provider and GitHub.
//
// Same shape as part 1 (handlers_organization_team_config.go): the existing
// teamID-only getter, then a field-by-field converter into a generated type of
// its own. Redaction is by construction (epic #1131 decision 10): the schema
// has no field for any secret, and the converters COMPUTE has_*,
// configuration_keys, webhook_configured and status rather than copying the
// values they are derived from. None of these reads decrypts anything or calls
// out to a provider or to GitHub.

// teamModelProviders reads the response of GetOrganizationTeamModelProviders. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamModelProviders(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamModelProvidersConfig, error) {
	providers, err := o.s.container.ModelProviderService().GetModelProvidersByTeamID(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamModelProvidersConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	// make(...,0,...): `providers` is a required array on a generated type.
	genProviders := make([]organizationsgen.AdminModelProvider, 0, len(providers))
	for i := range providers {
		converted, cerr := toGenAdminModelProvider(&providers[i])
		if cerr != nil {
			return organizationsgen.AdminTeamModelProvidersConfig{}, o.adminConfigInternalError(handler, teamID, cerr)
		}
		genProviders = append(genProviders, converted)
	}

	return organizationsgen.AdminTeamModelProvidersConfig{
		Providers: genProviders,
	}, nil
}

func toGenAdminModelProvider(p *models.ModelProviderResponse) (organizationsgen.AdminModelProvider, error) {
	id, err := parseAdminUUID("model provider", p.ID)
	if err != nil {
		return organizationsgen.AdminModelProvider{}, err
	}
	return organizationsgen.AdminModelProvider{
		Id:                id,
		Name:              p.Name,
		ProviderType:      p.ProviderType,
		Model:             p.Model,
		BaseUrl:           redactBaseURL(p.BaseURL),
		IsDefault:         p.IsDefault,
		HasApiKey:         p.HasAPIKey,
		ConfigurationKeys: configurationKeys(p.Configuration),
		CreatedAt:         p.CreatedAt,
		UpdatedAt:         p.UpdatedAt,
	}, nil
}

// teamEmbeddingProviders reads the response of GetOrganizationTeamEmbeddingProviders. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamEmbeddingProviders(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamEmbeddingProvidersConfig, error) {
	providers, err := o.s.container.EmbeddingProviderService().GetEmbeddingProvidersByTeamID(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamEmbeddingProvidersConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}
	coverage, err := o.s.container.EmbeddingStatusService().GetCoverage(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamEmbeddingProvidersConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	// make(...,0,...): `providers` is a required array on a generated type.
	genProviders := make([]organizationsgen.AdminEmbeddingProvider, 0, len(providers))
	for i := range providers {
		converted, cerr := toGenAdminEmbeddingProvider(&providers[i])
		if cerr != nil {
			return organizationsgen.AdminTeamEmbeddingProvidersConfig{}, o.adminConfigInternalError(handler, teamID, cerr)
		}
		genProviders = append(genProviders, converted)
	}

	return organizationsgen.AdminTeamEmbeddingProvidersConfig{
		Providers: genProviders,
		Coverage:  toGenAdminEmbeddingCoverage(coverage),
	}, nil
}

func toGenAdminEmbeddingProvider(p *models.EmbeddingProviderResponse) (organizationsgen.AdminEmbeddingProvider, error) {
	id, err := parseAdminUUID("embedding provider", p.ID)
	if err != nil {
		return organizationsgen.AdminEmbeddingProvider{}, err
	}
	return organizationsgen.AdminEmbeddingProvider{
		Id:                    id,
		Name:                  p.Name,
		ProviderType:          p.ProviderType,
		Model:                 p.Model,
		ChunkSize:             p.ChunkSize,
		ChunkOverlap:          p.ChunkOverlap,
		Concurrency:           p.Concurrency,
		BatchSize:             p.BatchSize,
		RequestTimeoutSeconds: p.RequestTimeoutSeconds,
		QueryPrefix:           p.QueryPrefix,
		DocumentPrefix:        p.DocumentPrefix,
		BaseUrl:               redactBaseURL(p.BaseURL),
		IsDefault:             p.IsDefault,
		HasApiKey:             p.HasAPIKey,
		ConfigurationKeys:     configurationKeys(p.Configuration),
		CreatedAt:             p.CreatedAt,
		UpdatedAt:             p.UpdatedAt,
	}, nil
}

func toGenAdminEmbeddingCoverage(c *models.EmbeddingCoverageResponse) organizationsgen.AdminEmbeddingCoverage {
	// make(...,0,...): `items` is a required array on a generated type.
	items := make([]organizationsgen.AdminEmbeddingCoverageItem, 0)
	if c == nil {
		return organizationsgen.AdminEmbeddingCoverage{Items: items}
	}
	for _, item := range c.Coverage {
		items = append(items, organizationsgen.AdminEmbeddingCoverageItem{
			EntityType:      item.EntityType,
			Total:           item.Total,
			Embedded:        item.Embedded,
			Pending:         item.Pending,
			EmbeddedPercent: item.EmbeddedPercent,
		})
	}
	return organizationsgen.AdminEmbeddingCoverage{
		HasActiveProvider: c.HasActiveProvider,
		ActiveModel:       c.ActiveModel,
		Items:             items,
	}
}

// teamEmailProvider reads the response of GetOrganizationTeamEmailProvider. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamEmailProvider(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamEmailProviderConfig, error) {
	// GetEffective ignores its userID (TeamEmailProviderService.Get discards
	// it), so the admin read passes none.
	eff, err := o.s.container.TeamEmailProviderService().GetEffective(ctx, "", teamID)
	if err != nil {
		return organizationsgen.AdminTeamEmailProviderConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	return toGenAdminEmailProvider(eff), nil
}

// toGenAdminEmailProvider maps the effective view field by field. LastError and
// the SMTP Username are deliberately never read.
func toGenAdminEmailProvider(eff *models.TeamEmailProviderEffective) organizationsgen.AdminTeamEmailProviderConfig {
	return organizationsgen.AdminTeamEmailProviderConfig{
		Configured:           eff.Configured,
		Source:               organizationsgen.AdminTeamConfigSource(eff.Source),
		EffectiveFromAddress: eff.EffectiveFromAddress,
		ProviderType:         eff.ProviderType,
		FromAddress:          eff.FromAddress,
		FromName:             eff.FromName,
		ReplyTo:              eff.ReplyTo,
		Settings:             toGenAdminEmailSettings(eff.Settings),
		HasSecret:            eff.HasCredential,
		LastSuccessAt:        eff.LastSuccessAt,
		LastErrorAt:          eff.LastErrorAt,
		Status:               adminEmailStatus(eff),
	}
}

func toGenAdminEmailSettings(s *models.TeamEmailProviderSettings) *organizationsgen.AdminEmailSettings {
	if s == nil {
		return nil
	}
	out := &organizationsgen.AdminEmailSettings{}
	if s.SMTP != nil {
		out.Smtp = &organizationsgen.AdminSMTPSettings{
			Host: s.SMTP.Host, Port: s.SMTP.Port, TlsMode: organizationsgen.SMTPTLSMode(effectiveSMTPTLSMode(s.SMTP.TLSMode)),
		}
	}
	if s.Mailgun != nil {
		baseURL := s.Mailgun.BaseURL
		out.Mailgun = &organizationsgen.AdminMailgunSettings{
			Domain:  s.Mailgun.Domain,
			BaseUrl: redactBaseURL(&baseURL),
		}
	}
	if s.Postmark != nil {
		out.Postmark = &organizationsgen.AdminPostmarkSettings{MessageStream: s.Postmark.MessageStream}
	}
	return out
}

// effectiveSMTPTLSMode is the mode a stored SMTP block sends with: empty — a
// row stored before #1602 — means opportunistic.
func effectiveSMTPTLSMode(mode string) string {
	if mode == "" {
		return string(organizationsgen.SMTPTLSModeOpportunistic)
	}
	return mode
}

// adminEmailStatus derives the provider's health from its two timestamps.
// TeamEmailProvider.IsHealthy reports a never-used provider as healthy; an
// operator view must not claim health nobody observed, so that case — and an
// inherited provider, whose health the team row cannot speak for — is `unknown`.
func adminEmailStatus(eff *models.TeamEmailProviderEffective) organizationsgen.AdminTeamEmailProviderConfigStatus {
	if eff.Source != string(models.SettingSourceTeam) || (eff.LastSuccessAt == nil && eff.LastErrorAt == nil) {
		return organizationsgen.Unknown
	}
	if eff.LastErrorAt == nil {
		return organizationsgen.Healthy
	}
	if eff.LastSuccessAt == nil || !eff.LastSuccessAt.After(*eff.LastErrorAt) {
		return organizationsgen.Failing
	}
	return organizationsgen.Healthy
}

// teamGitHubConfig reads the response of GetOrganizationTeamGitHubConfig. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamGitHubConfig(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamGitHubConfig, error) {
	var appConfig *organizationsgen.AdminGitHubAppConfig
	cfg, err := o.s.container.GitHubAppConfigService().GetAppConfig(ctx, teamID)
	switch {
	case errors.Is(err, services.ErrGitHubAppNotConfigured):
		// No App registered: the documented `app_config: null`, not an error.
	case err != nil:
		return organizationsgen.AdminTeamGitHubConfig{}, o.adminConfigInternalError(handler, teamID, err)
	default:
		converted, cerr := toGenAdminGitHubAppConfig(cfg)
		if cerr != nil {
			return organizationsgen.AdminTeamGitHubConfig{}, o.adminConfigInternalError(handler, teamID, cerr)
		}
		appConfig = &converted
	}

	status, err := o.s.container.GitHubAppService().GetOwnInstallationStatus(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamGitHubConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}
	inUse, err := o.s.container.GitHubAppService().GetInstallationStatus(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamGitHubConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}
	var source *organizationsgen.AdminTeamGitHubConfigSource
	if inUse.Source != nil {
		value := organizationsgen.AdminTeamGitHubConfigSource(*inUse.Source)
		source = &value
	}

	return organizationsgen.AdminTeamGitHubConfig{
		AppConfig:    appConfig,
		Installation: toGenAdminGitHubInstallation(status),
		Source:       source,
	}, nil
}

// toGenAdminGitHubAppConfig maps the App registration. WebhookURL embeds the
// routing token, so only whether one could be composed is reported.
func toGenAdminGitHubAppConfig(c *models.GitHubAppConfigResponse) (organizationsgen.AdminGitHubAppConfig, error) {
	id, err := parseAdminUUID("github app config", c.ID)
	if err != nil {
		return organizationsgen.AdminGitHubAppConfig{}, err
	}
	return organizationsgen.AdminGitHubAppConfig{
		Id:                id,
		AppId:             c.AppID,
		AppSlug:           c.AppSlug,
		ClientId:          c.ClientID,
		HasPrivateKey:     c.HasPrivateKey,
		HasClientSecret:   c.HasClientSecret,
		HasWebhookSecret:  c.HasWebhookSecret,
		WebhookConfigured: c.WebhookURL != "",
		CreatedAt:         c.CreatedAt,
		UpdatedAt:         c.UpdatedAt,
	}, nil
}

// toGenAdminGitHubInstallation maps the recorded installation. A team with no
// installation reports nulls rather than the zero id, login and time.
func toGenAdminGitHubInstallation(s *models.GitHubInstallationStatus) organizationsgen.AdminGitHubInstallation {
	if s == nil || !s.Installed {
		return organizationsgen.AdminGitHubInstallation{}
	}
	login := s.AccountLogin
	installationID := s.InstallationID
	var installedAt *time.Time
	if !s.InstalledAt.IsZero() {
		at := s.InstalledAt
		installedAt = &at
	}
	return organizationsgen.AdminGitHubInstallation{
		Installed:      true,
		AccountLogin:   &login,
		InstallationId: &installationID,
		Suspended:      s.Suspended,
		InstalledAt:    installedAt,
	}
}

// configurationKeys lists the sorted top-level keys of a provider's stored
// configuration JSON, never its values. Empty, non-object or invalid input
// yields `[]`.
func configurationKeys(raw string) []string {
	keys := make([]string, 0)
	if raw == "" {
		return keys
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return keys
	}
	for key := range decoded {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// redactBaseURL returns a free-text base URL without userinfo, query string or
// fragment, any of which could carry a credential. Anything that is not an
// absolute URL (no scheme or host — e.g. `user:pass@host`, which parses as an
// opaque URL) is `null`: it cannot be redacted with confidence.
func redactBaseURL(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	u, err := url.Parse(*raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return nil
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	redacted := u.String()
	return &redacted
}

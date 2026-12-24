package models

import (
	"encoding/json"
	"time"
)

// OrganizationEmailProvider is an organization's own outbound email provider
// (#1758, epic #1727). Its teams inherit it, and the organization's own mail
// goes through it. No row means that the instance provider applies.
//
// SecretEncrypted holds ciphertext and is tagged json:"-", so it can never be
// marshaled into a response.
type OrganizationEmailProvider struct {
	OrganizationID string `json:"organization_id" db:"organization_id"`
	// ProviderType is one of smtp|mailgun|postmark|sendgrid.
	ProviderType string `json:"provider_type" db:"provider_type"`
	// Settings holds the non-secret fields of ProviderType, as in
	// TeamEmailProvider.
	Settings        json.RawMessage `json:"settings" db:"settings"`
	SecretEncrypted string          `json:"-" db:"secret_encrypted"`
	FromAddress     string          `json:"from_address" db:"from_address"`
	FromName        *string         `json:"from_name,omitempty" db:"from_name"`
	ReplyTo         *string         `json:"reply_to,omitempty" db:"reply_to"`
	LastSuccessAt   *time.Time      `json:"last_success_at,omitempty" db:"last_success_at"`
	LastError       *string         `json:"last_error,omitempty" db:"last_error"`
	LastErrorAt     *time.Time      `json:"last_error_at,omitempty" db:"last_error_at"`
	CreatedAt       time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at" db:"updated_at"`
	Version         int64           `json:"version" db:"version"`
}

// IsHealthy reports whether the last observed send succeeded, by the rule of
// TeamEmailProvider.IsHealthy.
func (p *OrganizationEmailProvider) IsHealthy() bool {
	return emailDeliveryHealthy(p.LastSuccessAt, p.LastErrorAt)
}

// Identity is the part of the provider every recipient of its mail sees.
func (p *OrganizationEmailProvider) Identity() *EmailSenderIdentity {
	return &EmailSenderIdentity{FromAddress: p.FromAddress, FromName: p.FromName, ReplyTo: p.ReplyTo}
}

// EmailSenderIdentity is who mail comes from. It is all a team learns about its
// organization's provider: the rest is for the organization's admins.
type EmailSenderIdentity struct {
	FromAddress string  `json:"from_address"`
	FromName    *string `json:"from_name"`
	ReplyTo     *string `json:"reply_to"`
}

// OrganizationEmailProviderView is what an organization's email settings are
// answered from. Provider carries the ciphertext, so map it field by field.
type OrganizationEmailProviderView struct {
	// Provider is nil when the organization has none and uses the instance's.
	Provider *OrganizationEmailProvider
	// Settings is Provider.Settings in the shape of the request body, nil when
	// the stored settings cannot be decoded.
	Settings *TeamEmailProviderSettings
	// EffectiveFromAddress is where the organization's mail comes from: its own
	// provider's address, or else the instance's. Empty when neither exists.
	EffectiveFromAddress string
}

-- Organization email provider (#1758, epic #1727): the outbound email provider
-- an organization's teams inherit, and the one its own mail goes through.
--
-- No row means that the instance provider applies, as for team_email_providers.
-- Who changed the row is in the audit log. It is not a column here, because a
-- foreign key to users would make a user deletion and a save lock each other's
-- rows.
CREATE TABLE organization_email_providers (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    provider_type character varying(50) NOT NULL,
    settings jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_encrypted text NOT NULL,
    from_address character varying(320) NOT NULL,
    from_name character varying(255),
    reply_to character varying(320),
    last_success_at timestamp with time zone,
    last_error text,
    last_error_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    version bigint DEFAULT 1 NOT NULL
);

COMMENT ON TABLE organization_email_providers IS
    'Optional outbound email provider of an organization. Row absent = the instance provider applies.';
COMMENT ON COLUMN organization_email_providers.secret_encrypted IS
    'Base64 AES-256-GCM ciphertext of the provider''s single credential. Never logged, never serialized.';
COMMENT ON COLUMN organization_email_providers.settings IS
    'Non-secret per-type fields, shaped by provider_type like team_email_providers.settings.';

-- Organization invitations (#1740, epic #1726): an invitation by email to join
-- an organization with a role and, optionally, a place in some of its teams.
--
-- There is deliberately no unique index on (organization_id, invitee_email) for
-- pending rows: converted team invitations (#1742) keep their own tokens, so one
-- person may have several. The repository prevents duplicates when inviting.
CREATE TABLE organization_invitations (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    inviter_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    invitee_email    varchar(255) NOT NULL,
    role             varchar(20) NOT NULL,
    team_assignments jsonb NOT NULL DEFAULT '[]'::jsonb,
    token            varchar(255) NOT NULL,
    status           varchar(20) NOT NULL DEFAULT 'pending',
    expires_at       timestamptz NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT organization_invitations_token_key UNIQUE (token),
    CONSTRAINT organization_invitations_invitee_email_lowercase CHECK (invitee_email = lower(invitee_email)),
    CONSTRAINT organization_invitations_role_check CHECK (role IN ('admin', 'member')),
    CONSTRAINT organization_invitations_status_check
        CHECK (status IN ('pending', 'accepted', 'rejected', 'revoked')),
    CONSTRAINT organization_invitations_team_assignments_array CHECK (jsonb_typeof(team_assignments) = 'array')
);

CREATE INDEX idx_organization_invitations_organization_created
    ON organization_invitations (organization_id, created_at DESC);
CREATE INDEX idx_organization_invitations_invitee_email ON organization_invitations (invitee_email);

COMMENT ON COLUMN organization_invitations.team_assignments IS
    'Teams the invitee joins on acceptance: [{"team_id": uuid, "role": "admin"|"member"}].';

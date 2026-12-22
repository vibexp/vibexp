-- Organizations: the tenancy level above teams (#1730, epic #1725).
--
-- Every team and every user is moved into one automatically created default
-- organization, and teams.organization_id is NOT NULL from here on: there is
-- never a team without an organization. Resources (prompts, artifacts,
-- blueprints, memories, feeds, embeddings) do not get the column; their
-- organization is derived through the team.
--
-- Nothing reads the organization for an access decision yet.

CREATE TABLE organizations (
    id                   uuid         PRIMARY KEY DEFAULT public.uuid_generate_v4(),
    name                 varchar(100) NOT NULL,
    slug                 varchar(50)  NOT NULL,
    status               varchar(20)  NOT NULL DEFAULT 'active',
    is_default           boolean      NOT NULL DEFAULT false,
    allow_team_overrides jsonb        NOT NULL DEFAULT '{}'::jsonb,
    -- No foreign key on purpose. The organization outlives whoever created it,
    -- and a reference to users would put this table (and through it every team)
    -- in reach of a TRUNCATE users CASCADE.
    created_by           uuid,
    created_at           timestamptz  NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at           timestamptz  NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT organizations_slug_unique UNIQUE (slug),
    CONSTRAINT organizations_status_check CHECK (status IN ('active', 'suspended'))
);

-- At most one row may be the default.
CREATE UNIQUE INDEX organizations_single_default ON organizations (is_default) WHERE is_default;

COMMENT ON TABLE organizations IS
    'The tenancy level above teams. An instance holds exactly one (is_default) until creating a second is supported.';
COMMENT ON COLUMN organizations.allow_team_overrides IS
    'Which organization-owned settings a team may override, by setting name. Empty: nothing recorded.';
COMMENT ON COLUMN organizations.created_by IS
    'User who created the organization; NULL for the one the migration created. No foreign key.';

CREATE TABLE organization_members (
    organization_id uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role            varchar(20) NOT NULL DEFAULT 'member',
    default_team_id uuid        REFERENCES teams (id) ON DELETE SET NULL,
    removed_at      timestamptz,
    purge_after     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (organization_id, user_id),
    CONSTRAINT organization_members_role_check CHECK (role IN ('owner', 'admin', 'member'))
);

CREATE INDEX idx_organization_members_user_id ON organization_members (user_id);
CREATE INDEX idx_organization_members_default_team_id ON organization_members (default_team_id);

COMMENT ON COLUMN organization_members.default_team_id IS
    'The team this member lands on in this organization.';
COMMENT ON COLUMN organization_members.removed_at IS
    'Set when the member was removed; NULL while the membership is active.';
COMMENT ON COLUMN organization_members.purge_after IS
    'When a removed member''s private workspace may be deleted; NULL while the membership is active.';

INSERT INTO organizations (name, slug, is_default) VALUES ('Default organization', 'default', true);

INSERT INTO organization_members (organization_id, user_id, role, default_team_id)
SELECT o.id, u.id, 'member', u.default_team_id
FROM users u CROSS JOIN organizations o
WHERE o.is_default;

-- teams -----------------------------------------------------------------------

ALTER TABLE teams ADD COLUMN organization_id uuid;
UPDATE teams SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE teams
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT teams_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE RESTRICT,
    -- Redundant with the primary key; it exists as the target of
    -- team_members_team_organization_fkey below.
    ADD CONSTRAINT teams_id_organization_unique UNIQUE (id, organization_id);
CREATE INDEX idx_teams_organization_id ON teams (organization_id);

-- team_members ----------------------------------------------------------------
--
-- The two composite keys together make "a team member is a member of the team's
-- organization" a fact the database enforces: the first pins organization_id to
-- the team's, the second requires the user to be in that organization.

-- A team and its owner's membership used to be written by two statements, so an
-- interrupted creation could leave an owner without a row. Team access is
-- decided from team_members, so repair those first (as 006 did once before).
INSERT INTO team_members (team_id, user_id, role)
SELECT t.id, t.owner_id, 'owner' FROM teams t
ON CONFLICT ON CONSTRAINT team_members_unique DO NOTHING;

ALTER TABLE team_members ADD COLUMN organization_id uuid;
UPDATE team_members tm SET organization_id = t.organization_id FROM teams t WHERE t.id = tm.team_id;
ALTER TABLE team_members
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT team_members_team_organization_fkey
        FOREIGN KEY (team_id, organization_id) REFERENCES teams (id, organization_id) ON DELETE CASCADE,
    ADD CONSTRAINT team_members_organization_member_fkey
        FOREIGN KEY (organization_id, user_id)
        REFERENCES organization_members (organization_id, user_id) ON DELETE CASCADE;
CREATE INDEX idx_team_members_organization_user ON team_members (organization_id, user_id);

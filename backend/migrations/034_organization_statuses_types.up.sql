-- Organization statuses and artifact types (#1760, epic #1727).
--
-- A custom status or a custom type belongs to a team or to an organization. An
-- organization's rows are inherited by every one of its teams, which add their
-- own on top. The application refuses a slug that already exists at the other
-- level, under a lock on the organization row, because no unique index can span a
-- team and its organization. The exception is a slug a private workspace already
-- had when the organization took it: both rows stay, and in that workspace its own
-- one applies.

-- ---------------------------------------------------------------------------
-- team_statuses
-- ---------------------------------------------------------------------------

ALTER TABLE team_statuses
    ALTER COLUMN team_id DROP NOT NULL,
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ADD CONSTRAINT team_statuses_one_owner CHECK (num_nonnulls(team_id, organization_id) = 1);

-- Also serves the per-organization, per-type list.
CREATE UNIQUE INDEX team_statuses_organization_resource_slug_key
    ON team_statuses (organization_id, resource_type, slug)
    WHERE organization_id IS NOT NULL;

COMMENT ON TABLE team_statuses IS
    'Custom resource statuses of a team (epic #1263) or of an organization, inherited by its teams (#1760). System statuses are not stored here: they are defined in Go (internal/models/status.go).';
COMMENT ON COLUMN team_statuses.team_id IS
    'Owning team; NULL for a status an organization owns. Exactly one of team_id and organization_id is set.';
COMMENT ON COLUMN team_statuses.organization_id IS
    'Owning organization; NULL for a status a team owns.';

-- ---------------------------------------------------------------------------
-- types
-- ---------------------------------------------------------------------------

ALTER TABLE types
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ADD CONSTRAINT types_one_owner CHECK (
        num_nonnulls(team_id, organization_id) = CASE WHEN is_system THEN 0 ELSE 1 END
    );

-- The global index covered every row without a team. An organization's row has
-- no team either, so it must be left out, or two organizations could not use
-- the same slug.
DROP INDEX idx_types_global_unique;
CREATE UNIQUE INDEX idx_types_global_unique
    ON types (resource_type, slug)
    WHERE team_id IS NULL AND organization_id IS NULL;

CREATE UNIQUE INDEX idx_types_organization_unique
    ON types (organization_id, resource_type, slug)
    WHERE organization_id IS NOT NULL;

COMMENT ON TABLE types IS
    'Resource-type-agnostic category taxonomy keyed by (resource_type, slug): global system rows, rows an organization owns and rows a team owns.';
COMMENT ON COLUMN types.team_id IS
    'Owning team; NULL for a global system default and for a type an organization owns.';
COMMENT ON COLUMN types.organization_id IS
    'Owning organization, whose teams all inherit the type; NULL for a global system default and for a type a team owns.';

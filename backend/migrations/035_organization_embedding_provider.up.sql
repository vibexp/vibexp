-- Organization embedding provider (#1755, epic #1727): a provider belongs to a
-- team or to an organization, and an organization has at most one.
--
-- Team rows are legacy and read-only from here on. A team that has one keeps
-- using it. Any other team uses its organization's provider once it has been
-- switched to it; until then it searches by keyword.

-- Rows without a team are the ones migration 003 could not attribute. Nothing
-- has been able to read or use them since, and they have no owner to keep them for.
DELETE FROM embedding_providers WHERE team_id IS NULL;

ALTER TABLE embedding_providers
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ALTER COLUMN user_id DROP NOT NULL,
    ADD CONSTRAINT embedding_providers_one_owner
        CHECK (num_nonnulls(team_id, organization_id) = 1),
    -- user_id cascades when the user is deleted. An organization's provider must
    -- outlive the admin who saved it, so it names no user; the audit log does.
    ADD CONSTRAINT embedding_providers_user_matches_owner
        CHECK ((user_id IS NULL) = (organization_id IS NOT NULL));

CREATE UNIQUE INDEX idx_embedding_providers_organization
    ON embedding_providers (organization_id)
    WHERE organization_id IS NOT NULL;

-- Which provider a team has been switched to. A team that already has content is
-- not switched by a save: nothing of it is embedded with that model yet, so a
-- semantic search would find nothing where the keyword search still does.
ALTER TABLE teams
    ADD COLUMN organization_embedding_provider_id uuid
        REFERENCES embedding_providers (id) ON DELETE SET NULL;

COMMENT ON COLUMN teams.organization_embedding_provider_id IS
    'The organization embedding provider this team has been switched to. NULL: its own legacy provider, or keyword search.';
COMMENT ON COLUMN embedding_providers.organization_id IS
    'Owning organization, at most one provider each. Exactly one of team_id and organization_id is set.';
COMMENT ON COLUMN embedding_providers.team_id IS
    'Owning team of a legacy, read-only provider. While a team has one it is used instead of the organization''s.';
COMMENT ON COLUMN embedding_providers.user_id IS
    'The user who created a team provider. NULL for an organization provider, which must outlive its author.';

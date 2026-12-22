-- Team slugs are unique per organization (#1735, epic #1725).
--
-- They were unique per owner, so two owners could both have "engineering" and a
-- slug named no particular team. From here on a shared team's slug is unique in
-- its organization, and a user has one personal team per organization. Personal
-- teams keep whatever slug they have: nearly all share "private-workspace", and
-- a lookup finds only the caller's own.

-- Dropped first: it also covers personal teams, whose slugs a renamed team may
-- now share, so it would reject such a rename.
ALTER TABLE teams DROP CONSTRAINT teams_owner_slug_unique;

DO $$
DECLARE
    -- Reserved for personal teams, so that it always names the caller's own.
    -- Matches models.PersonalTeamSlug.
    reserved constant text := 'private-workspace';
    t         record;
    new_slug  text;
    n         int;
BEGIN
    -- 1. One personal team per owner. A user's default team is the one they
    --    use, otherwise the oldest. Any other becomes an ordinary team: nothing
    --    is deleted, and its owner may delete it.
    FOR t IN
        SELECT id, organization_id, name FROM (
            SELECT tm.id, tm.organization_id, tm.name, row_number() OVER (
                PARTITION BY tm.organization_id, tm.owner_id
                ORDER BY (tm.id = u.default_team_id) IS TRUE DESC, tm.created_at, tm.id
            ) AS rank
            FROM teams tm JOIN users u ON u.id = tm.owner_id
            WHERE tm.is_personal
        ) ranked
        WHERE rank > 1
    LOOP
        UPDATE teams SET is_personal = false WHERE id = t.id;
        INSERT INTO audit_events (actor_type, source, operation, outcome,
                                  organization_id, team_id, team_name, resource_type, resource_id, resource_name, metadata)
        VALUES ('system', 'system', 'team.updated', 'success', t.organization_id::text, t.id, t.name, 'team', t.id, t.name,
                jsonb_build_object('is_personal', jsonb_build_object('old', true, 'new', false),
                                   'reason', 'one_personal_team_per_organization'));
    END LOOP;

    -- 2. Unique slugs. The oldest team keeps the slug; later ones get the first
    --    free suffix, as a new team does.
    FOR t IN
        SELECT id, organization_id, name, slug FROM (
            SELECT tm.*, row_number() OVER (
                PARTITION BY tm.organization_id, tm.slug ORDER BY tm.created_at, tm.id
            ) AS rank
            FROM teams tm
            WHERE NOT tm.is_personal
        ) ranked
        WHERE rank > 1 OR slug = reserved
        ORDER BY created_at, id
    LOOP
        n := 1;
        LOOP
            new_slug := rtrim(left(t.slug, 50 - length('-' || n)), '-') || '-' || n;
            EXIT WHEN NOT EXISTS (
                SELECT 1 FROM teams o
                WHERE o.organization_id = t.organization_id AND o.slug = new_slug AND NOT o.is_personal
            );
            n := n + 1;
        END LOOP;
        UPDATE teams SET slug = new_slug WHERE id = t.id;
        INSERT INTO audit_events (actor_type, source, operation, outcome,
                                  organization_id, team_id, team_name, resource_type, resource_id, resource_name, metadata)
        VALUES ('system', 'system', 'team.updated', 'success', t.organization_id::text, t.id, t.name, 'team', t.id, t.name,
                jsonb_build_object('slug', jsonb_build_object('old', t.slug, 'new', new_slug),
                                   'reason', 'slug_unique_per_organization'));
    END LOOP;
END $$;

CREATE UNIQUE INDEX teams_organization_slug_unique ON teams (organization_id, slug) WHERE NOT is_personal;
CREATE UNIQUE INDEX teams_organization_personal_unique ON teams (organization_id, owner_id) WHERE is_personal;

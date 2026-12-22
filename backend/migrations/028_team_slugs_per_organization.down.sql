-- The renames stay: the old slugs are not unique, and the audit log has them.
DROP INDEX IF EXISTS teams_organization_personal_unique;
DROP INDEX IF EXISTS teams_organization_slug_unique;

-- An owner's personal team and one of their shared teams may share a slug now,
-- which the old constraint does not allow. The shared team gets a suffix.
DO $$
DECLARE
    t        record;
    new_slug text;
    n        int;
BEGIN
    FOR t IN
        SELECT s.id, s.owner_id, s.slug FROM teams s
        WHERE NOT s.is_personal AND EXISTS (
            SELECT 1 FROM teams p WHERE p.owner_id = s.owner_id AND p.slug = s.slug AND p.id <> s.id
        )
        ORDER BY s.created_at, s.id
    LOOP
        n := 1;
        LOOP
            new_slug := rtrim(left(t.slug, 50 - length('-' || n)), '-') || '-' || n;
            EXIT WHEN NOT EXISTS (SELECT 1 FROM teams o WHERE o.owner_id = t.owner_id AND o.slug = new_slug);
            n := n + 1;
        END LOOP;
        UPDATE teams SET slug = new_slug WHERE id = t.id;
    END LOOP;
END $$;

ALTER TABLE teams ADD CONSTRAINT teams_owner_slug_unique UNIQUE (owner_id, slug);

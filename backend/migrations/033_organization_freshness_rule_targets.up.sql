-- Organization freshness rule targets (#1999, epic #1993):
-- An organization freshness rule can target all teams (both NULL), one shared
-- team (team_id set, project_id NULL), or one project of that team (both set).
-- Composite FKs guarantee that the target team belongs to the rule's
-- organization and the target project belongs to that team, and cascade-delete
-- the rule if the target team or project is deleted.

ALTER TABLE organization_freshness_rules
    ADD COLUMN team_id uuid,
    ADD COLUMN project_id uuid,
    ADD CONSTRAINT organization_freshness_rules_project_requires_team
        CHECK (project_id IS NULL OR team_id IS NOT NULL),
    ADD CONSTRAINT fk_organization_freshness_rules_team_org
        FOREIGN KEY (team_id, organization_id) REFERENCES teams (id, organization_id) ON DELETE CASCADE,
    ADD CONSTRAINT fk_organization_freshness_rules_project_team
        FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;

CREATE INDEX idx_organization_freshness_rules_team
    ON organization_freshness_rules (organization_id, team_id)
    WHERE team_id IS NOT NULL;

CREATE INDEX idx_organization_freshness_rules_project
    ON organization_freshness_rules (project_id)
    WHERE project_id IS NOT NULL;

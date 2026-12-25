-- GitHub's id of the repository a blueprint was imported from (#1962). The
-- address in source_repo can be taken over by another repository, the id cannot.
-- NULL until the next import of the blueprint, which then sets it.
ALTER TABLE blueprints ADD COLUMN source_repo_id bigint;

COMMENT ON COLUMN blueprints.source_repo_id IS
    'GitHub repository id of source_repo. NULL when not imported, or last imported before #1962.';

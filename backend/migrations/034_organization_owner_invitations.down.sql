-- The narrower check cannot hold owner invitations, in any state, so they are
-- deleted. Memberships that came from accepted ones stay.
DELETE FROM organization_invitations WHERE role = 'owner';

ALTER TABLE organization_invitations
    DROP CONSTRAINT organization_invitations_role_check,
    ADD CONSTRAINT organization_invitations_role_check CHECK (role IN ('admin', 'member'));

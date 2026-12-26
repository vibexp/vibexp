-- An instance admin names the first owner of a new organization by email (#1779),
-- so an invitation can now give the owner role. Only that path creates one; the
-- organization's own invitations still offer admin and member.
ALTER TABLE organization_invitations
    DROP CONSTRAINT organization_invitations_role_check,
    ADD CONSTRAINT organization_invitations_role_check CHECK (role IN ('owner', 'admin', 'member'));

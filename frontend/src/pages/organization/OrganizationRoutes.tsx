import { Navigate, Route, Routes } from 'react-router'

import { useCurrentOrganization } from '@/hooks/useOrganizationPermissions'
import { NotFound } from '@/pages/errors/NotFound'

import { OrganizationMembers } from './OrganizationMembers'

/**
 * The Organization area (`/organization/*`, #1749). There is no organization
 * switcher, so it always shows the user's organization (the instance's
 * default one) and carries no id in the URL.
 */
export function OrganizationRoutes() {
  const organization = useCurrentOrganization()
  if (!organization) return <NotFound />
  return (
    <Routes>
      <Route index element={<Navigate to="members" replace />} />
      <Route
        path="members"
        element={
          // Keyed on the organization so nothing of one carries to another.
          <OrganizationMembers
            key={organization.id}
            organization={organization}
          />
        }
      />
      <Route path="*" element={<NotFound />} />
    </Routes>
  )
}

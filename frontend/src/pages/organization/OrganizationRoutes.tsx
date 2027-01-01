import { Navigate, Route, Routes } from 'react-router'

import {
  useCurrentOrganization,
  useOrganizationPermissions,
} from '@/hooks/useOrganizationPermissions'
import { NotFound } from '@/pages/errors/NotFound'

import { OrganizationMemberDetail } from './members/OrganizationMemberDetail'
import { OrganizationAudit } from './OrganizationAudit'
import { OrganizationMembers } from './OrganizationMembers'
import type { OrganizationTab } from './OrganizationTabs'
import { OrganizationTabs } from './OrganizationTabs'
import { OrganizationTeams } from './OrganizationTeams'
import { OrganizationProjectDetail } from './projects/OrganizationProjectDetail'
import { OrganizationProjects } from './projects/OrganizationProjects'
import { OrganizationSettingsRoutes } from './settings/OrganizationSettingsRoutes'
import { OrganizationSettingsUnavailable } from './settings/OrganizationSettingsUnavailable'
import { OrganizationTeamDetail } from './teams/OrganizationTeamDetail'

/**
 * The Organization area (`/organization/*`, #1749). There is no organization
 * switcher, so it always shows the user's organization (the instance's
 * default one) and carries no id in the URL.
 *
 * The Teams section (#1751) needs `org.team.manage`: without it there is no
 * tab, and a direct visit is not found rather than a request that answers 403.
 * So do a team's configuration and the Projects section (#1777). A member's
 * page decides for itself, since instance admins see the account there.
 * The Settings section (#1763) needs `org.settings.update` and the Audit log
 * (#1776) `org.audit.read` in the same way.
 */
export function OrganizationRoutes() {
  const organization = useCurrentOrganization()
  const { can } = useOrganizationPermissions(organization)
  if (!organization) return <OrganizationSettingsUnavailable />
  const canManageTeams = can('org.team.manage')
  const canUpdateSettings = can('org.settings.update')
  const canReadAudit = can('org.audit.read')

  const tabs: OrganizationTab[] = [
    { label: 'Members', href: '/organization/members' },
  ]
  if (canManageTeams) {
    tabs.push(
      { label: 'Teams', href: '/organization/teams' },
      { label: 'Projects', href: '/organization/projects' }
    )
  }
  if (canReadAudit) {
    tabs.push({ label: 'Audit log', href: '/organization/audit' })
  }
  if (canUpdateSettings) {
    tabs.push({ label: 'Settings', href: '/organization/settings' })
  }

  return (
    <div className="space-y-6">
      {/* One section needs no tab bar. */}
      {tabs.length > 1 && <OrganizationTabs tabs={tabs} />}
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
        <Route
          path="members/:userId"
          element={
            <OrganizationMemberDetail
              key={organization.id}
              organization={organization}
            />
          }
        />
        <Route
          path="teams"
          element={
            canManageTeams ? (
              <OrganizationTeams
                key={organization.id}
                organization={organization}
              />
            ) : (
              <NotFound />
            )
          }
        />
        <Route
          path="teams/:teamId"
          element={
            canManageTeams ? (
              <OrganizationTeamDetail
                key={organization.id}
                organization={organization}
              />
            ) : (
              <NotFound />
            )
          }
        />
        <Route
          path="projects"
          element={
            canManageTeams ? (
              <OrganizationProjects
                key={organization.id}
                organization={organization}
              />
            ) : (
              <NotFound />
            )
          }
        />
        <Route
          path="projects/:projectId"
          element={
            canManageTeams ? (
              <OrganizationProjectDetail
                key={organization.id}
                organization={organization}
              />
            ) : (
              <NotFound />
            )
          }
        />
        <Route
          path="settings/*"
          element={
            canUpdateSettings ? (
              <OrganizationSettingsRoutes
                key={organization.id}
                organization={organization}
              />
            ) : (
              <OrganizationSettingsUnavailable />
            )
          }
        />
        <Route
          path="audit"
          element={
            canReadAudit ? (
              <OrganizationAudit
                key={organization.id}
                organization={organization}
              />
            ) : (
              <NotFound />
            )
          }
        />
        <Route path="*" element={<NotFound />} />
      </Routes>
    </div>
  )
}

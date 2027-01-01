import type { ReactNode } from 'react'
import { Route, Routes } from 'react-router'

import { SharedTeamReadOnlyState } from '@/components/SharedTeamReadOnlyGuard'
import {
  hasTeamContentAccess,
  hasTeamManagementAccess,
  isSharedTeamAccess,
  isTeamMember,
} from '@/hooks/usePermissions'
import { ProjectCreate } from '@/pages/teams/projects/ProjectCreate'
import { ProjectDetails } from '@/pages/teams/projects/ProjectDetails'
import { ProjectEdit } from '@/pages/teams/projects/ProjectEdit'
import { ProjectMigrate } from '@/pages/teams/projects/ProjectMigrate'
import { Projects } from '@/pages/teams/projects/Projects'
import { SettingsAudit } from '@/pages/teams/settings/audit/SettingsAudit'
import { Customization } from '@/pages/teams/settings/customization/Customization'
import { Statuses } from '@/pages/teams/settings/customization/Statuses'
import { EmailProvider } from '@/pages/teams/settings/email-provider/EmailProvider'
import { EmbeddingProviders } from '@/pages/teams/settings/embedding-providers/EmbeddingProviders'
import { FreshnessSettings } from '@/pages/teams/settings/freshness/FreshnessSettings'
import { GitHubIntegration } from '@/pages/teams/settings/integrations/github/GitHubIntegration'
import { ModelProviders } from '@/pages/teams/settings/model-providers/ModelProviders'
import { SearchSettings } from '@/pages/teams/settings/search/SearchSettings'
import { TeamSettings } from '@/pages/teams/settings/TeamSettings'
import { TeamAnalyticsPage } from '@/pages/teams/TeamAnalyticsPage'
import { TeamDetailsPage } from '@/pages/teams/TeamDetailsPage'
import type { Team } from '@/services/teamService'

/**
 * Routes for the team scope, relative to the `teams/:id/*` mount point in
 * `routes.tsx` (#539).
 *
 * Mirrors `pages/admin/AdminRoutes.tsx`: a `path="x/*"` mount whose element
 * renders chrome plus this nested `<Routes>`. That is the established idiom for
 * a scoped subtree in this SPA — `<Outlet>` appears nowhere in the codebase, so
 * using it here would introduce a second routing pattern.
 *
 * `TeamDetailsPage` and `TeamAnalyticsPage` still resolve the team from `:id`
 * themselves, exactly as they did after #538, so this mount changes nothing
 * about how they behave. Only `TeamSettings` takes the team the layout already
 * resolved.
 *
 * `reloadToken` is bumped by the layout when a header action changed the team
 * or its roster (#666). Only the Overview tab renders roster data, so it is the
 * only route that takes it.
 */
export function TeamRoutes({
  team,
  reloadToken = 0,
}: Readonly<{ team: Team; reloadToken?: number }>) {
  // Projects read views admit members and share readers (`hasTeamContentAccess`),
  // while non-reader org managers see `TeamContentUnavailable` (#1817, #1714).
  const content = (page: ReactNode) =>
    hasTeamContentAccess(team) ? page : <TeamContentUnavailable />

  // Write-only project routes are blocked for read-only share readers (#1714).
  const projectWrite = (page: ReactNode) => {
    if (isSharedTeamAccess(team)) {
      return (
        <SharedTeamReadOnlyState
          section="Project editing"
          teamName={team.name}
          backTo={`/teams/${team.id}/projects`}
          backLabel="Back to projects"
        />
      )
    }
    return content(page)
  }

  // Analytics is member-only: non-member managers see `TeamContentUnavailable`,
  // share readers see a clear read-only notice (#1714).
  const analytics = (page: ReactNode) => {
    if (isTeamMember(team)) return page
    if (isSharedTeamAccess(team)) {
      return (
        <SharedTeamReadOnlyState
          section="Analytics"
          teamName={team.name}
          backTo={`/teams/${team.id}`}
          backLabel="Back to team overview"
        />
      )
    }
    return <TeamContentUnavailable />
  }

  // Settings requires management access (`member`, `manager`, `manager_shared`);
  // pure share readers (`access: 'shared'`) get a clear read-only notice (#1714).
  const management = (page: ReactNode) =>
    hasTeamManagementAccess(team) ? (
      page
    ) : (
      <SharedTeamReadOnlyState
        section="Team settings"
        teamName={team.name}
        backTo={`/teams/${team.id}`}
        backLabel="Back to team overview"
      />
    )

  return (
    <Routes>
      <Route index element={<TeamDetailsPage reloadToken={reloadToken} />} />
      <Route path="analytics" element={analytics(<TeamAnalyticsPage />)} />
      {/* Projects sit beside analytics, NOT under settings/ (#542). `create`
          before `:slug` for legibility; `:slug/edit` matches every other
          resource in the app rather than the old `edit/:slug`. */}
      <Route path="projects" element={content(<Projects />)} />
      <Route path="projects/create" element={projectWrite(<ProjectCreate />)} />
      <Route path="projects/:slug" element={content(<ProjectDetails />)} />
      <Route
        path="projects/:slug/edit"
        element={projectWrite(<ProjectEdit />)}
      />
      <Route
        path="projects/:slug/migrate"
        element={projectWrite(<ProjectMigrate />)}
      />
      <Route
        path="settings"
        element={management(<TeamSettings team={team} />)}
      />
      {/* The team-scoped configuration pages, relocated in #540 and extended
          with the email provider in #506. Each one takes the team the layout
          resolved from the URL — none of them may read `useTeam()` (#584).
          React fires child effects before parent effects, so on a cold
          deep-link a page's load effect runs BEFORE TeamScopeLayout's
          `setCurrentTeam` sync, and the ambient team is still whichever one was
          last persisted. */}
      <Route
        path="settings/search"
        element={management(<SearchSettings team={team} />)}
      />
      <Route
        path="settings/freshness"
        element={management(<FreshnessSettings team={team} />)}
      />
      <Route
        path="settings/email-provider"
        element={management(<EmailProvider team={team} />)}
      />
      <Route
        path="settings/model-providers"
        element={management(<ModelProviders team={team} />)}
      />
      <Route
        path="settings/embedding-providers"
        element={management(<EmbeddingProviders key={team.id} team={team} />)}
      />
      <Route
        path="settings/customization"
        element={management(<Customization team={team} />)}
      />
      <Route
        path="settings/statuses"
        element={management(<Statuses team={team} />)}
      />
      <Route
        path="settings/integrations/github"
        element={management(<GitHubIntegration team={team} />)}
      />
      {/* The cross-team copy audit log (#836, epic #827). Owner/admin only —
          the page gates itself on the URL team's `team.settings.update`, since
          a card hidden on the hub is still reachable by deep link. */}
      <Route
        path="settings/audit"
        element={management(<SettingsAudit team={team} />)}
      />
      <Route path="*" element={<TeamNotFound />} />
    </Routes>
  )
}

/**
 * Shown on a content route (projects, analytics) of a team the user manages
 * but is not a member of (#1817). It keeps the team chrome and tab bar, like
 * the in-shell 404 below.
 */
function TeamContentUnavailable() {
  return (
    <div className="space-y-2" data-testid="team-content-unavailable">
      <h1 className="text-xl font-semibold">Content not available</h1>
      <p className="text-muted-foreground text-sm">
        You manage this team but are not a member of it, so its content is not
        available.
      </p>
    </div>
  )
}

/**
 * In-shell 404 so an unknown `/teams/:id/**` path keeps the team chrome and tab
 * bar instead of bouncing the user out to the app-level NotFound. Same intent
 * as `AdminRoutes`' `AdminNotFound`.
 */
function TeamNotFound() {
  return (
    <div className="space-y-2">
      <h1 className="text-xl font-semibold">Page not found</h1>
      <p className="text-muted-foreground text-sm">
        That team page does not exist.
      </p>
    </div>
  )
}

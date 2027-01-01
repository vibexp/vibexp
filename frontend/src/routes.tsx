import { Navigate, Route, Routes, useParams } from 'react-router'

import { PageHeader } from '@/components/PageHeader'
import { RequireMemberTeam } from '@/components/SharedTeamReadOnlyGuard'
import { Activities } from '@/pages/activities/Activities'
import { AgentChat } from '@/pages/agents/AgentChat'
import { AgentConversations } from '@/pages/agents/AgentConversations'
import { AgentDetails } from '@/pages/agents/AgentDetails'
import { AgentEditor } from '@/pages/agents/AgentEditor'
import { Agents } from '@/pages/agents/Agents'
import { AgentTasks } from '@/pages/agents/AgentTasks'
import { ArtifactCreate } from '@/pages/artifacts/ArtifactCreate'
import { ArtifactEdit } from '@/pages/artifacts/ArtifactEdit'
import { Artifacts } from '@/pages/artifacts/Artifacts'
import { ArtifactVersions } from '@/pages/artifacts/ArtifactVersions'
import { ArtifactView } from '@/pages/artifacts/ArtifactView'
import { BlueprintCreate } from '@/pages/blueprints/BlueprintCreate'
import { BlueprintEdit } from '@/pages/blueprints/BlueprintEdit'
import { Blueprints } from '@/pages/blueprints/Blueprints'
import { BlueprintVersions } from '@/pages/blueprints/BlueprintVersions'
import { BlueprintView } from '@/pages/blueprints/BlueprintView'
import { Connect } from '@/pages/connect/Connect'
import { CONNECT_PATHS } from '@/pages/connect/connectTabs'
import { NotFound } from '@/pages/errors/NotFound'
import { FeedEdit } from '@/pages/feeds/FeedEdit'
import { FeedItemView } from '@/pages/feeds/FeedItemView'
import { FeedNew } from '@/pages/feeds/FeedNew'
import { Feeds } from '@/pages/feeds/Feeds'
import { FeedView } from '@/pages/feeds/FeedView'
import { Home } from '@/pages/home/Home'
import { Memories } from '@/pages/memories/Memories'
import { MemoryCreate } from '@/pages/memories/MemoryCreate'
import { MemoryEdit } from '@/pages/memories/MemoryEdit'
import { MemoryVersions } from '@/pages/memories/MemoryVersions'
import { MemoryView } from '@/pages/memories/MemoryView'
import { Notifications } from '@/pages/notifications/Notifications'
import { OrganizationRoutes } from '@/pages/organization/OrganizationRoutes'
import { PromptGallery } from '@/pages/prompt-gallery/PromptGallery'
import { PromptGalleryCategory } from '@/pages/prompt-gallery/PromptGalleryCategory'
import { PromptGalleryDetail } from '@/pages/prompt-gallery/PromptGalleryDetail'
import { PromptDetail } from '@/pages/prompts/PromptDetail'
import { PromptEditor } from '@/pages/prompts/PromptEditor'
import { Prompts } from '@/pages/prompts/Prompts'
import { PromptVersions } from '@/pages/prompts/PromptVersions'
import { KnowledgePulse } from '@/pages/pulse/KnowledgePulse'
import { Search } from '@/pages/search/Search'
import { AccountSettings } from '@/pages/settings/account/AccountSettings'
import { APIKeys } from '@/pages/settings/api-keys/APIKeys'
import { NotificationPreferences } from '@/pages/settings/notifications/NotificationPreferences'
import { Settings } from '@/pages/settings/Settings'
import { Showcase } from '@/pages/Showcase'
import { Teams } from '@/pages/teams/Teams'
import { TeamScopeLayout } from '@/pages/teams/TeamScopeLayout'

function ComingSoon({ title }: Readonly<{ title: string }>) {
  return (
    <div className="mx-auto max-w-4xl">
      <PageHeader title={title} description="This page is coming soon." />
    </div>
  )
}

/**
 * Redirects for the resource paths retired by #920.
 *
 * They are permanent, not transitional. `/feed-items/:itemId` in particular is
 * baked into notification emails already sent and into MCP responses already
 * handed to an agent (the backend still mints that shape in
 * `internal/services/notifications/event_listener.go` and `mcp_feed_tools.go`),
 * so it has to keep resolving — deleting it breaks links we do not own.
 *
 * `<Navigate>` does not interpolate route params, so a redirect that carries
 * one needs a wrapper that reads it with `useParams` and rebuilds the target.
 * `replace` on both keeps the old URL out of the history stack, so Back leaves
 * the page instead of bouncing back through the redirect.
 */
export function AgentsAddRedirect() {
  return <Navigate to="/agents/new" replace />
}

export function FeedItemRedirect() {
  const { itemId } = useParams<{ itemId: string }>()
  // `useParams` hands back a decoded segment, so re-encode when rebuilding.
  return (
    <Navigate to={`/feeds/items/${encodeURIComponent(itemId ?? '')}`} replace />
  )
}

export function AppRoutes() {
  return (
    <Routes>
      <Route index element={<Home />} />
      <Route path="search" element={<Search />} />
      <Route
        path="pulse"
        element={
          <RequireMemberTeam section="Knowledge pulse">
            <KnowledgePulse />
          </RequireMemberTeam>
        }
      />
      <Route path="showcase" element={<Showcase />} />
      <Route path="prompts" element={<Prompts />} />
      <Route
        path="prompts/new"
        element={
          <RequireMemberTeam section="Editing prompts">
            <PromptEditor />
          </RequireMemberTeam>
        }
      />
      <Route path="prompts/:slug" element={<PromptDetail />} />
      <Route
        path="prompts/:slug/edit"
        element={
          <RequireMemberTeam section="Editing prompts">
            <PromptEditor />
          </RequireMemberTeam>
        }
      />
      <Route
        path="prompts/:slug/versions"
        element={
          <RequireMemberTeam section="Version history">
            <PromptVersions />
          </RequireMemberTeam>
        }
      />
      <Route path="prompt-gallery" element={<PromptGallery />} />
      <Route
        path="prompt-gallery/:category"
        element={<PromptGalleryCategory />}
      />
      {/* The gallery detail nests under its category. The retired
          `/prompt-gallery/prompt/:id` needs no redirect route of its own: it is
          already an instance of this pattern (`:category` = "prompt"), and
          `PromptGalleryDetail` rewrites the segment to the real category once
          the payload arrives. A `<Navigate>` could not do that job — the old
          URL does not carry the category, so nothing can build the target
          without the fetch. */}
      <Route
        path="prompt-gallery/:category/:id"
        element={<PromptGalleryDetail />}
      />
      <Route path="artifacts" element={<Artifacts />} />
      <Route
        path="artifacts/new"
        element={
          <RequireMemberTeam section="Editing artifacts">
            <ArtifactCreate />
          </RequireMemberTeam>
        }
      />
      <Route path="artifacts/:project/:slug" element={<ArtifactView />} />
      <Route
        path="artifacts/:project/:slug/edit"
        element={
          <RequireMemberTeam section="Editing artifacts">
            <ArtifactEdit />
          </RequireMemberTeam>
        }
      />
      <Route
        path="artifacts/:project/:slug/versions"
        element={
          <RequireMemberTeam section="Version history">
            <ArtifactVersions />
          </RequireMemberTeam>
        }
      />
      <Route path="blueprints" element={<Blueprints />} />
      <Route
        path="blueprints/new"
        element={
          <RequireMemberTeam section="Editing blueprints">
            <BlueprintCreate />
          </RequireMemberTeam>
        }
      />
      <Route path="blueprints/:project/:slug" element={<BlueprintView />} />
      <Route
        path="blueprints/:project/:slug/edit"
        element={
          <RequireMemberTeam section="Editing blueprints">
            <BlueprintEdit />
          </RequireMemberTeam>
        }
      />
      <Route
        path="blueprints/:project/:slug/versions"
        element={
          <RequireMemberTeam section="Version history">
            <BlueprintVersions />
          </RequireMemberTeam>
        }
      />
      <Route
        path="feeds"
        element={
          <RequireMemberTeam section="AI Feeds">
            <Feeds />
          </RequireMemberTeam>
        }
      />
      <Route
        path="feeds/new"
        element={
          <RequireMemberTeam section="AI Feeds">
            <FeedNew />
          </RequireMemberTeam>
        }
      />
      <Route
        path="feeds/:feedId"
        element={
          <RequireMemberTeam section="AI Feeds">
            <FeedView />
          </RequireMemberTeam>
        }
      />
      <Route
        path="feeds/:feedId/edit"
        element={
          <RequireMemberTeam section="AI Feeds">
            <FeedEdit />
          </RequireMemberTeam>
        }
      />
      <Route
        path="feeds/items/:itemId"
        element={
          <RequireMemberTeam section="AI Feeds">
            <FeedItemView />
          </RequireMemberTeam>
        }
      />
      <Route path="feed-items/:itemId" element={<FeedItemRedirect />} />
      <Route path="memories" element={<Memories />} />
      <Route
        path="memories/new"
        element={
          <RequireMemberTeam section="Editing memories">
            <MemoryCreate />
          </RequireMemberTeam>
        }
      />
      <Route path="memories/:id" element={<MemoryView />} />
      <Route
        path="memories/:id/edit"
        element={
          <RequireMemberTeam section="Editing memories">
            <MemoryEdit />
          </RequireMemberTeam>
        }
      />
      <Route
        path="memories/:id/versions"
        element={
          <RequireMemberTeam section="Version history">
            <MemoryVersions />
          </RequireMemberTeam>
        }
      />
      <Route
        path="agents"
        element={
          <RequireMemberTeam section="Agents">
            <Agents />
          </RequireMemberTeam>
        }
      />
      <Route
        path="agents/new"
        element={
          <RequireMemberTeam section="Agents">
            <AgentEditor />
          </RequireMemberTeam>
        }
      />
      <Route path="agents/add" element={<AgentsAddRedirect />} />
      <Route
        path="agents/:id"
        element={
          <RequireMemberTeam section="Agents">
            <AgentDetails />
          </RequireMemberTeam>
        }
      />
      <Route
        path="agents/:id/edit"
        element={
          <RequireMemberTeam section="Agents">
            <AgentEditor />
          </RequireMemberTeam>
        }
      />
      <Route
        path="agents/:id/chat"
        element={
          <RequireMemberTeam section="Agents">
            <AgentChat />
          </RequireMemberTeam>
        }
      />
      <Route
        path="agents/:id/conversations"
        element={
          <RequireMemberTeam section="Agents">
            <AgentConversations />
          </RequireMemberTeam>
        }
      />
      <Route
        path="agents/:id/tasks"
        element={
          <RequireMemberTeam section="Agents">
            <AgentTasks />
          </RequireMemberTeam>
        }
      />
      {/* One Connect page, one tab per way of connecting. `/connect` and an
          unknown tab land on MCP (the page redirects). */}
      <Route path="connect" element={<Connect />} />
      <Route path="connect/:tab" element={<Connect />} />
      {/* The four pages' retired URLs, kept so old links and bookmarks land
          on the matching tab. */}
      <Route
        path="integrations/cli"
        element={<Navigate to={CONNECT_PATHS.cli} replace />}
      />
      <Route
        path="integrations/rest-apis"
        element={<Navigate to={CONNECT_PATHS.restApi} replace />}
      />
      <Route
        path="integrations/api-client"
        element={<Navigate to={CONNECT_PATHS.apiClient} replace />}
      />
      <Route
        path="mcp-servers/vibexp-mcp"
        element={<Navigate to={CONNECT_PATHS.mcp} replace />}
      />
      <Route
        path="mcp-servers/*"
        element={<ComingSoon title="MCP Servers" />}
      />
      <Route path="notifications" element={<Notifications />} />
      <Route path="settings" element={<Settings />} />
      <Route path="settings/account" element={<AccountSettings />} />
      <Route path="settings/activities" element={<Activities />} />
      <Route
        path="settings/notifications"
        element={<NotificationPreferences />}
      />
      <Route path="settings/api-keys" element={<APIKeys />} />
      <Route path="teams" element={<Teams />} />
      {/* The organization area (#1749). The `/*` mounts its own nested
          routes, as `teams/:id/*` does. */}
      <Route path="organization/*" element={<OrganizationRoutes />} />
      {/* The `/*` is load-bearing: a bare `teams/:id` silently breaks every
          nested path. Mirrors App.tsx's `/admin/*` mount (#539). */}
      <Route path="teams/:id/*" element={<TeamScopeLayout />} />
      {/* There is deliberately no `settings/*` catch-all (#593). Epic #536
          moved every team-scoped surface to `/teams/**`, so the retired paths
          under /settings must fall through to `NotFound` — which says the page
          may have moved — rather than a "coming soon" placeholder claiming a
          page that already exists was never built. Decision 9 of #536 chose
          deletion over redirection, so no alias belongs here either.
          `routeCutover.test.ts` fails the build if this comes back. */}
      {/* `/admin/**` is NOT here: the instance-admin portal is a top-level
          branch in App.tsx with its own shell and no team/project providers
          (#456). */}
      <Route path="*" element={<NotFound />} />
    </Routes>
  )
}

import { useCallback } from 'react'
import { Link, useParams } from 'react-router'

import { useBreadcrumbLeaf } from '@/components/layout/ShellContext'
import { PageHeader } from '@/components/PageHeader'
import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import { formatDate } from '@/lib/time'
import { NotFound } from '@/pages/errors/NotFound'

import { DetailScaffold } from '../DetailScaffold'
import { useRecord } from '../useRecord'
import { useTabParam } from '../useTabParam'
import type { OrganizationProject } from './organizationProjectsService'
import { organizationProjectsService } from './organizationProjectsService'
import { resourceCountLabel } from './projectChartData'
import { ProjectConfigTab } from './ProjectConfigTab'
import { ProjectOverviewTab } from './ProjectOverviewTab'

/** A metadata cell. */
function Field({
  label,
  children,
}: Readonly<{ label: string; children: React.ReactNode }>) {
  return (
    <div>
      <p className="text-muted-foreground text-xs">{label}</p>
      <div className="text-sm break-words">{children}</div>
    </div>
  )
}

/**
 * The resource-count panel is driven by the response, not by a hardcoded type
 * list.
 *
 * The API reports only the five **project-scoped** tables plus their total
 * (#453, feed items and the total since #1143) — agents and feeds have no
 * `project_id`, so they are absent rather than reported as `0`,
 * which would read as "this project has no agents" when the truth is "agents do
 * not belong to projects". A hardcoded list here would reintroduce exactly that
 * lie, and would silently drop a type the API adds later.
 */
function ResourceCounts({
  counts,
}: Readonly<{ counts: OrganizationProject['resource_counts'] }>) {
  const entries = Object.entries(counts)
  return (
    <div className="space-y-2">
      <h2 className="text-sm font-semibold">Resources</h2>
      <Card>
        <CardContent className="grid grid-cols-2 gap-4 py-4 sm:grid-cols-4">
          {entries.map(([key, value]) => (
            <div key={key}>
              <p className="text-muted-foreground text-xs">
                {/* Fall back to the raw key so a type added to the API shows up
                    labelled-ish rather than not at all. */}
                {resourceCountLabel(key) ?? key}
              </p>
              <p className="text-2xl font-semibold tabular-nums">
                {String(value)}
              </p>
            </div>
          ))}
        </CardContent>
      </Card>
    </div>
  )
}

const TABS = ['overview', 'configuration'] as const

/**
 * One project of the organization's shared teams (#1777), for holders of
 * `org.team.manage`: where it belongs, how much is in it and what governs it,
 * never its content. Radix unmounts inactive tabs, so the configuration is
 * fetched only when its tab is opened.
 */
export function OrganizationProjectDetail({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { projectId = '' } = useParams<{ projectId: string }>()
  const { can } = useOrganizationPermissions(organization)
  const [tab, setTab] = useTabParam(TABS)
  const load = useCallback(
    () => organizationProjectsService.get(organization.id, projectId),
    [organization.id, projectId]
  )
  const {
    data: project,
    loading,
    error,
    notFound,
  } = useRecord(load, 'Failed to load the project')

  useBreadcrumbLeaf(project ? ['Projects', project.name] : null)

  if (notFound) return <NotFound />

  return (
    <DetailScaffold
      backTo="/organization/projects"
      backLabel="Back to projects"
      loading={loading}
      error={error}
      errorTitle="Failed to load the project"
    >
      {project && (
        <>
          <PageHeader title={project.name} description={project.slug} />
          <Card>
            <CardContent className="grid grid-cols-1 gap-4 py-4 sm:grid-cols-4">
              <Field label="Team">
                <Link
                  to={`/organization/teams/${project.team.id}`}
                  className="hover:underline"
                >
                  {project.team.name}
                </Link>
              </Field>
              <Field label="Owner">
                {can('org.member.role.update') ? (
                  <Link
                    to={`/organization/members/${project.owner.id}`}
                    className="hover:underline"
                  >
                    {project.owner.email}
                  </Link>
                ) : (
                  project.owner.email
                )}
              </Field>
              <Field label="Created">{formatDate(project.created_at)}</Field>
              <Field label="Updated">{formatDate(project.updated_at)}</Field>
            </CardContent>
          </Card>

          <ResourceCounts counts={project.resource_counts} />

          <Tabs value={tab} onValueChange={setTab} className="space-y-6">
            <TabsList>
              <TabsTrigger value="overview">Overview</TabsTrigger>
              <TabsTrigger value="configuration">Configuration</TabsTrigger>
            </TabsList>
            <TabsContent value="overview">
              <ProjectOverviewTab
                organizationId={organization.id}
                projectId={project.id}
                resourceCounts={project.resource_counts}
              />
            </TabsContent>
            <TabsContent value="configuration">
              <ProjectConfigTab
                organizationId={organization.id}
                projectId={project.id}
                projectName={project.name}
                teamId={project.team.id}
              />
            </TabsContent>
          </Tabs>
        </>
      )}
    </DetailScaffold>
  )
}

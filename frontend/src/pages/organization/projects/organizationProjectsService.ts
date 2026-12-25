import type { components, operations } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export type OrganizationProject = components['schemas']['OrganizationProject']
export type OrganizationProjectList =
  components['schemas']['AdminProjectListResponse']
export type OrganizationProjectListItem =
  OrganizationProjectList['projects'][number]
export type OrganizationProjectListParams = NonNullable<
  operations['listOrganizationProjects']['parameters']['query']
>
export type OrganizationProjectSort = NonNullable<
  OrganizationProjectListParams['sort_by']
>
/** A time range and bucket size; an absent bound uses the server's default. */
export type ProjectMetricsParams = NonNullable<
  operations['getOrganizationProjectResourceCreationMetrics']['parameters']['query']
>

const inProject = (organizationId: string, projectId: string) => ({
  organization_id: organizationId,
  project_id: projectId,
})

/**
 * The projects of the organization's shared teams (#1773). Counts and names
 * only, never content. Every call needs `org.team.manage`.
 */
export const organizationProjectsService = {
  list(
    organizationId: string,
    query: OrganizationProjectListParams
  ): Promise<OrganizationProjectList> {
    return unwrap(
      generatedClient.GET('/api/v1/organizations/{organization_id}/projects', {
        params: { path: { organization_id: organizationId }, query },
      })
    )
  },

  get(organizationId: string, projectId: string): Promise<OrganizationProject> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/projects/{project_id}',
        { params: { path: inProject(organizationId, projectId) } }
      )
    )
  },

  getConfig(organizationId: string, projectId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/projects/{project_id}/config',
        { params: { path: inProject(organizationId, projectId) } }
      )
    )
  },

  getCreationMetrics(
    organizationId: string,
    projectId: string,
    query: ProjectMetricsParams
  ) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/projects/{project_id}/resource-creation-metrics',
        { params: { path: inProject(organizationId, projectId), query } }
      )
    )
  },

  getAccessMetrics(
    organizationId: string,
    projectId: string,
    query: ProjectMetricsParams
  ) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/projects/{project_id}/resource-access-metrics',
        { params: { path: inProject(organizationId, projectId), query } }
      )
    )
  },
}

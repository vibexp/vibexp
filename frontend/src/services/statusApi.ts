import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import type {
  CreateStatusRequest,
  DeleteStatusResponse,
  StatusDefinition,
  StatusResourceType,
} from './statusService'
import { statusService } from './statusService'
import type { DefinitionOwner } from './typeApi'

/**
 * The status operations of one owner. A team and an organization (#1765) have
 * the same ones on different paths, so the list and the forms are written
 * against this and work for both.
 */
export interface StatusApi {
  /** Entries with another source are read-only here. */
  owner: DefinitionOwner
  /** System statuses first, then the custom ones, each with its usage. */
  list: (resourceType: StatusResourceType) => Promise<StatusDefinition[]>
  create: (request: CreateStatusRequest) => Promise<StatusDefinition>
  /** Only the display name can change; the slug is immutable. */
  rename: (id: string, name: string) => Promise<StatusDefinition>
  remove: (id: string) => Promise<DeleteStatusResponse>
}

export function teamStatusApi(teamId: string): StatusApi {
  return {
    owner: 'team',
    list: resourceType => statusService.list(teamId, resourceType),
    create: request => statusService.create(teamId, request),
    rename: (id, name) => statusService.rename(teamId, id, name),
    remove: id => statusService.remove(teamId, id),
  }
}

/** Every operation needs `org.settings.update`, reading included. */
export function organizationStatusApi(organizationId: string): StatusApi {
  const path = { organization_id: organizationId }
  return {
    owner: 'organization',
    list: async resourceType => {
      const response = await unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/statuses',
          { params: { path, query: { resource_type: resourceType } } }
        )
      )
      return response.statuses
    },
    create: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/statuses',
          { params: { path }, body: request }
        )
      ),
    rename: (id, name) =>
      unwrap(
        generatedClient.PATCH(
          '/api/v1/organizations/{organization_id}/settings/statuses/{id}',
          { params: { path: { ...path, id } }, body: { name } }
        )
      ),
    remove: id =>
      unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/statuses/{id}',
          { params: { path: { ...path, id } } }
        )
      ),
  }
}

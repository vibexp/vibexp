import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import type { CreateTypeRequest, Type } from './typeService'
import { typeService } from './typeService'

/**
 * The resource type operations of one owner. A team and an organization (#1765)
 * have the same ones on different paths. Copying from another team is not one
 * of them: only a team can do that.
 */
export interface TypeApi {
  /** System types first, then the custom ones. */
  list: (resourceType: string) => Promise<Type[]>
  create: (request: CreateTypeRequest) => Promise<Type>
  remove: (id: string) => Promise<void>
}

export function teamTypeApi(teamId: string): TypeApi {
  return {
    list: resourceType => typeService.getTypes(teamId, resourceType),
    create: request => typeService.createType(teamId, request),
    remove: id => typeService.deleteType(teamId, id),
  }
}

/** Every operation needs `org.settings.update`, reading included. */
export function organizationTypeApi(organizationId: string): TypeApi {
  const path = { organization_id: organizationId }
  return {
    list: async resourceType => {
      const response = await unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/types',
          { params: { path, query: { resource_type: resourceType } } }
        )
      )
      return response.types
    },
    create: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/types',
          { params: { path }, body: request }
        )
      ),
    remove: async id => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/types/{id}',
          { params: { path: { ...path, id } } }
        )
      )
    },
  }
}

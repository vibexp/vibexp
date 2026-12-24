import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import type { CreateTypeRequest, Type } from './typeService'
import { typeService } from './typeService'

/** Where a status or a type comes from. */
export type DefinitionSource = components['schemas']['DefinitionSource']

/** Whose settings page manages the custom statuses and types. */
export type DefinitionOwner = Exclude<DefinitionSource, 'system'>

/**
 * The resource type operations of one owner. A team and an organization (#1765)
 * have the same ones on different paths. Copying from another team is not one
 * of them: only a team can do that.
 */
export interface TypeApi {
  /** Entries with another source are read-only here. */
  owner: DefinitionOwner
  /** System types first, then the custom ones. */
  list: (resourceType: string) => Promise<Type[]>
  create: (request: CreateTypeRequest) => Promise<Type>
  remove: (id: string) => Promise<void>
}

export function teamTypeApi(teamId: string): TypeApi {
  return {
    owner: 'team',
    list: resourceType => typeService.getTypes(teamId, resourceType),
    create: request => typeService.createType(teamId, request),
    remove: id => typeService.deleteType(teamId, id),
  }
}

/** Every operation needs `org.settings.update`, reading included. */
export function organizationTypeApi(organizationId: string): TypeApi {
  const path = { organization_id: organizationId }
  return {
    owner: 'organization',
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

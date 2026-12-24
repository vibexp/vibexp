import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import type {
  CreateModelProviderRequest,
  ListProviderModelsRequest,
  ModelProviderResponse,
  ProviderModelList,
  UpdateModelProviderRequest,
  ValidateModelProviderRequest,
  ValidateModelProviderResponse,
} from './modelProviderService'
import { modelProviderService } from './modelProviderService'

/**
 * The model provider operations of one owner. A team and an organization (#1763)
 * have the same ones on different paths, so the list and the form are written
 * against this and work for both.
 */
export interface ModelProviderApi {
  list: () => Promise<ModelProviderResponse[]>
  create: (
    request: CreateModelProviderRequest
  ) => Promise<ModelProviderResponse>
  update: (
    id: string,
    request: UpdateModelProviderRequest
  ) => Promise<ModelProviderResponse>
  remove: (id: string) => Promise<void>
  validate: (
    request: ValidateModelProviderRequest
  ) => Promise<ValidateModelProviderResponse>
  listModels: (request: ListProviderModelsRequest) => Promise<ProviderModelList>
}

export function teamModelProviderApi(teamId: string): ModelProviderApi {
  return {
    list: () => modelProviderService.getModelProviders(teamId),
    create: request =>
      modelProviderService.createModelProvider(teamId, request),
    update: (id, request) =>
      modelProviderService.updateModelProvider(teamId, id, request),
    remove: id => modelProviderService.deleteModelProvider(teamId, id),
    validate: request =>
      modelProviderService.validateModelProvider(teamId, request),
    listModels: request =>
      modelProviderService.listProviderModels(teamId, request),
  }
}

/** Every operation needs `org.settings.update`, reading included. */
export function organizationModelProviderApi(
  organizationId: string
): ModelProviderApi {
  const path = { organization_id: organizationId }
  return {
    list: () =>
      unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/model-providers',
          { params: { path } }
        )
      ),
    create: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/model-providers',
          { params: { path }, body: request }
        )
      ),
    update: (id, request) =>
      unwrap(
        generatedClient.PATCH(
          '/api/v1/organizations/{organization_id}/settings/model-providers/{provider_id}',
          { params: { path: { ...path, provider_id: id } }, body: request }
        )
      ),
    remove: async id => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/model-providers/{provider_id}',
          { params: { path: { ...path, provider_id: id } } }
        )
      )
    },
    validate: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/model-providers/validate',
          { params: { path }, body: request }
        )
      ),
    listModels: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/model-providers/models',
          { params: { path }, body: request }
        )
      ),
  }
}

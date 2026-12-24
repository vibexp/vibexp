import { Route, Routes } from 'react-router'

import { PageHeader } from '@/components/PageHeader'
import { SettingSection } from '@/components/settings/SettingsGrid'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { NotFound } from '@/pages/errors/NotFound'

import { ORGANIZATION_SETTINGS_CARDS } from './organization-settings-cards'
import { OrganizationArtifactTypes } from './OrganizationArtifactTypes'
import { OrganizationEmbeddingProvider } from './OrganizationEmbeddingProvider'
import { OrganizationGitHubApp } from './OrganizationGitHubApp'
import { OrganizationModelProviders } from './OrganizationModelProviders'
import { OrganizationStatuses } from './OrganizationStatuses'

/**
 * `/organization/settings/*` (#1763): the hub and one route per page.
 * `OrganizationRoutes` gates all of it on `org.settings.update`.
 */
export function OrganizationSettingsRoutes({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  return (
    <Routes>
      <Route
        index
        element={
          <div className="space-y-8">
            <PageHeader
              title="Organization settings"
              description={`Settings for every team of ${organization.name}.`}
            />
            <SettingSection
              title="Configuration"
              items={ORGANIZATION_SETTINGS_CARDS}
            />
          </div>
        }
      />
      <Route
        path="model-providers"
        element={<OrganizationModelProviders organization={organization} />}
      />
      <Route
        path="embedding-provider"
        element={<OrganizationEmbeddingProvider organization={organization} />}
      />
      <Route
        path="github"
        element={<OrganizationGitHubApp organization={organization} />}
      />
      <Route
        path="artifact-types"
        element={<OrganizationArtifactTypes organization={organization} />}
      />
      <Route
        path="statuses"
        element={<OrganizationStatuses organization={organization} />}
      />
      <Route path="*" element={<NotFound />} />
    </Routes>
  )
}

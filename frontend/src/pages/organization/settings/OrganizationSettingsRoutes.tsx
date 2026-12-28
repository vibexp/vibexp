import { Navigate, Route, Routes } from 'react-router'

import { PageHeader } from '@/components/PageHeader'
import { SettingSection } from '@/components/settings/SettingsGrid'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { NotFound } from '@/pages/errors/NotFound'

import { OrganizationMigrationOverviewNotice } from './migration/OrganizationMigrationOverviewNotice'
import { ORGANIZATION_SETTINGS_CARDS } from './organization-settings-cards'
import { OrganizationAiSummary } from './OrganizationAiSummary'
import { OrganizationArtifactTypes } from './OrganizationArtifactTypes'
import { OrganizationEmailProvider } from './OrganizationEmailProvider'
import { OrganizationEmbeddingProvider } from './OrganizationEmbeddingProvider'
import { OrganizationFreshness } from './OrganizationFreshness'
import { OrganizationGitHubApp } from './OrganizationGitHubApp'
import { OrganizationModelProviders } from './OrganizationModelProviders'
import { OrganizationSearchSettings } from './OrganizationSearchSettings'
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
            <OrganizationMigrationOverviewNotice organization={organization} />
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
      <Route
        path="search"
        element={<OrganizationSearchSettings organization={organization} />}
      />
      <Route
        path="ai-summary"
        element={<OrganizationAiSummary organization={organization} />}
      />
      <Route
        path="email-provider"
        element={<OrganizationEmailProvider organization={organization} />}
      />
      <Route
        path="freshness"
        element={<OrganizationFreshness organization={organization} />}
      />
      <Route
        path="overrides"
        element={<Navigate to="/organization/settings" replace />}
      />
      <Route path="*" element={<NotFound />} />
    </Routes>
  )
}

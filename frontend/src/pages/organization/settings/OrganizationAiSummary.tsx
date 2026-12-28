import { Info } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router'

import { PageHeader } from '@/components/PageHeader'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import {
  AiSummaryCard,
  type AiSummaryTexts,
} from '@/pages/teams/settings/model-providers/AiSummaryCard'
import { organizationAISummarySettingsApi } from '@/services/aiSummarySettingsApi'
import { organizationModelProviderApi } from '@/services/modelProviderApi'
import type { ModelProviderResponse } from '@/services/modelProviderService'
import { getErrorMessage } from '@/utils/errorHandling'

import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'

const TEXTS: AiSummaryTexts = {
  description:
    'Let search summarize its top results in teams that do not use their own AI summary settings.',
  enableHint: 'Summarize the top search results with a model.',
  customized: 'Customized for the organization',
  defaultProvider: "Each team's default",
}

type Providers =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'ready'; list: ModelProviderResponse[] }

/** The AI summary settings the organization's teams inherit (#1764, #2001). */
export function OrganizationAiSummary({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const api = useMemo(
    () => organizationAISummarySettingsApi(organization.id),
    [organization.id]
  )
  const [providers, setProviders] = useState<Providers>({ status: 'loading' })

  useEffect(() => {
    let cancelled = false
    organizationModelProviderApi(organization.id)
      .list()
      .then(list => {
        if (!cancelled) setProviders({ status: 'ready', list })
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setProviders({ status: 'error', message: getErrorMessage(error) })
        }
      })
    return () => {
      cancelled = true
    }
  }, [organization.id, reloadKey])

  return (
    <div className="space-y-6">
      <PageHeader
        title="AI Summary"
        description="How search summarizes its results in the organization's teams."
      />
      <OrganizationSettingMigrationBanner
        organization={organization}
        group="ai_summary"
        onMigrated={() => {
          setReloadKey(k => k + 1)
        }}
      />
      {providers.status === 'loading' && <Skeleton className="h-40 w-full" />}
      {/* Without the list, a stored provider would look like the default. */}
      {providers.status === 'error' && (
        <Alert variant="destructive">
          <AlertTitle>Could not load the model providers</AlertTitle>
          <AlertDescription>{providers.message}</AlertDescription>
        </Alert>
      )}
      {providers.status === 'ready' && (
        <>
          {!providers.list.some(provider => provider.is_default) && (
            <Alert>
              <Info className="size-4" />
              <AlertTitle>
                The organization has no default model provider
              </AlertTitle>
              <AlertDescription>
                <p>
                  With &ldquo;{TEXTS.defaultProvider}&rdquo; selected, the
                  summary works only in teams that use a default provider of
                  their own.{' '}
                  <Link
                    className="underline underline-offset-4"
                    to="/organization/settings/model-providers"
                  >
                    Set a default model provider
                  </Link>
                </p>
              </AlertDescription>
            </Alert>
          )}
          <AiSummaryCard
            api={api}
            ownSource="organization"
            canEdit
            providers={providers.list}
            reloadKey={reloadKey}
            texts={TEXTS}
          />
        </>
      )}
    </div>
  )
}

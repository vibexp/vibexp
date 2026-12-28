import { AlertTriangle, Loader2 } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { describeInterval } from '@/pages/teams/settings/freshness/freshnessOptions'
import {
  detectPreset,
  RANKING_PRESETS,
} from '@/pages/teams/settings/search/searchRankingPresets'
import type { AISummarySettingsView } from '@/services/aiSummarySettingsApi'
import type { EmailProviderView } from '@/services/emailProviderApi'
import type { FreshnessSettingsView } from '@/services/freshnessSettingsApi'
import type { ModelProviderResponse } from '@/services/modelProviderService'
import type { OrganizationGitHubMigrationPreview } from '@/services/organizationSettingsMigrationService'
import type { SearchSettingsView } from '@/services/searchSettingsApi'

export type CopyPreviewData =
  | { kind: 'search'; team: SearchSettingsView }
  | { kind: 'ai_summary'; team: AISummarySettingsView }
  | { kind: 'freshness'; team: FreshnessSettingsView }
  | {
      kind: 'model_providers'
      teamProviders: ModelProviderResponse[]
      orgProviders: ModelProviderResponse[]
    }
  | { kind: 'email'; team: EmailProviderView }
  | { kind: 'github'; preview: OrganizationGitHubMigrationPreview }

interface CopyFromTeamPreviewProps {
  loading: boolean
  error: string | null
  preview: CopyPreviewData | null
  organizationHasValue: boolean
  replaceExisting: boolean
  onReplaceChange: (replace: boolean) => void
}

function ReplaceWarning({
  message,
  replaceExisting,
  onReplaceChange,
}: Readonly<{
  message: string
  replaceExisting: boolean
  onReplaceChange: (replace: boolean) => void
}>) {
  return (
    <Alert className="border-warning/30 bg-warning-subtle text-foreground [&>svg]:text-warning">
      <AlertTriangle className="size-4" />
      <AlertTitle>Will replace existing organization settings</AlertTitle>
      <AlertDescription className="space-y-2">
        <p>{message}</p>
        <div className="flex items-center gap-2 pt-1">
          <Checkbox
            id="confirm-replace-org-setting"
            checked={replaceExisting}
            onCheckedChange={checked => {
              onReplaceChange(checked === true)
            }}
          />
          <Label
            htmlFor="confirm-replace-org-setting"
            className="cursor-pointer text-xs font-medium"
          >
            Replace the organization&apos;s current value
          </Label>
        </div>
      </AlertDescription>
    </Alert>
  )
}

export function normalizeProviderUrl(url?: string | null): string {
  let normalized = (url ?? '').trim().toLowerCase()
  while (normalized.endsWith('/')) {
    normalized = normalized.slice(0, -1)
  }
  return normalized
}

export function classifyModelProviderMatches(
  teamProviders: ModelProviderResponse[],
  orgProviders: ModelProviderResponse[]
) {
  const orgByName = new Map(
    orgProviders.map(provider => [provider.name.toLowerCase(), provider])
  )
  const conflicting: ModelProviderResponse[] = []
  const identical: ModelProviderResponse[] = []
  for (const provider of teamProviders) {
    const match = orgByName.get(provider.name.toLowerCase())
    if (!match) continue
    const sameEndpoint =
      match.provider_type === provider.provider_type &&
      normalizeProviderUrl(match.base_url) ===
        normalizeProviderUrl(provider.base_url)
    if (sameEndpoint) {
      identical.push(provider)
    } else {
      conflicting.push(provider)
    }
  }
  return { conflicting, identical }
}

function ModelProvidersPreview({
  teamProviders,
  orgProviders,
  replaceExisting,
  onReplaceChange,
}: Readonly<{
  teamProviders: ModelProviderResponse[]
  orgProviders: ModelProviderResponse[]
  replaceExisting: boolean
  onReplaceChange: (replace: boolean) => void
}>) {
  const { conflicting, identical } = classifyModelProviderMatches(
    teamProviders,
    orgProviders
  )

  return (
    <div className="space-y-3 text-sm">
      <div className="rounded-md border p-3">
        <p className="mb-2 font-medium">
          Providers to copy ({String(teamProviders.length)}):
        </p>
        <ul className="list-disc space-y-1 pl-5 text-xs">
          {teamProviders.map(provider => (
            <li key={provider.id}>
              <span className="font-medium">{provider.name}</span> (
              {provider.provider_type} — {provider.model})
              {provider.is_default ? ' · Default' : ''}
              {provider.has_api_key ? ' · Stored API key copied on server' : ''}
            </li>
          ))}
        </ul>
      </div>
      {conflicting.length > 0 && (
        <ReplaceWarning
          message={`The organization already has ${String(conflicting.length)} provider(s) with the same name but different endpoint settings (${conflicting.map(p => p.name).join(', ')}). Check below to overwrite them.`}
          replaceExisting={replaceExisting}
          onReplaceChange={onReplaceChange}
        />
      )}
      {conflicting.length === 0 && identical.length > 0 && (
        <ReplaceWarning
          message={`The organization already has ${String(identical.length)} matching provider(s) (${identical.map(p => p.name).join(', ')}). Leave unchecked to skip them, or check below to overwrite them with the team's keys.`}
          replaceExisting={replaceExisting}
          onReplaceChange={onReplaceChange}
        />
      )}
    </div>
  )
}

function GitHubMovePreview({
  preview,
}: Readonly<{
  preview: OrganizationGitHubMigrationPreview
}>) {
  return (
    <div className="space-y-3 text-sm">
      <div className="space-y-2 rounded-md border p-3">
        <p className="font-medium">
          GitHub App {preview.app_slug ?? preview.app_id ?? ''}
          {preview.installed && preview.account_login
            ? ` — installed on ${preview.account_login}`
            : ' — not connected to GitHub yet'}
        </p>
        <p>
          Every shared team ({String(preview.shared_teams_count)}) gets access
          to this App&apos;s repositories once moved and active.
        </p>
        {preview.repositories_unavailable ? (
          <p className="text-muted-foreground text-xs">
            Repositories could not be listed right now; review access on GitHub
            before confirming.
          </p>
        ) : (
          preview.repositories.length > 0 && (
            <ul className="max-h-28 list-disc overflow-y-auto pl-5 text-xs">
              {preview.repositories.map(repo => (
                <li key={repo.id}>
                  {repo.full_name}
                  {repo.private ? ' (private)' : ''}
                </li>
              ))}
            </ul>
          )
        )}
        {preview.affected_projects.length > 0 && (
          <p className="text-warning text-xs">
            {String(preview.affected_projects.length)} project(s) on other
            shared teams are linked through a different team GitHub App.
          </p>
        )}
      </div>

      {preview.organization_has_app && (
        <Alert
          variant="destructive"
          data-testid="github-move-remove-existing-warning"
        >
          <AlertTriangle className="size-4" />
          <AlertTitle>
            Remove the organization&apos;s GitHub App first
          </AlertTitle>
          <AlertDescription>
            Your organization already has a GitHub App. Remove the existing
            organization GitHub App before moving this team&apos;s App.
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}

export function CopyFromTeamPreview({
  loading,
  error,
  preview,
  organizationHasValue,
  replaceExisting,
  onReplaceChange,
}: Readonly<CopyFromTeamPreviewProps>) {
  if (loading) {
    return (
      <p className="text-muted-foreground flex items-center gap-2 text-sm">
        <Loader2 className="size-4 animate-spin" />
        Loading preview…
      </p>
    )
  }

  if (error) {
    return (
      <Alert variant="destructive">
        <AlertTitle>Could not load preview</AlertTitle>
        <AlertDescription>{error}</AlertDescription>
      </Alert>
    )
  }

  if (!preview) return null

  if (preview.kind === 'model_providers') {
    return (
      <ModelProvidersPreview
        teamProviders={preview.teamProviders}
        orgProviders={preview.orgProviders}
        replaceExisting={replaceExisting}
        onReplaceChange={onReplaceChange}
      />
    )
  }

  if (preview.kind === 'github') {
    return <GitHubMovePreview preview={preview.preview} />
  }

  return (
    <div className="space-y-3 text-sm" data-testid="copy-preview-details">
      <div className="rounded-md border p-3">
        {preview.kind === 'search' &&
          (() => {
            const presetId = detectPreset(preview.team.values)
            const preset = RANKING_PRESETS.find(p => p.id === presetId)
            return (
              <div className="space-y-1">
                <p className="font-medium">
                  Ranking profile: {preset ? preset.label : 'Custom'}
                </p>
                <p className="text-muted-foreground text-xs">
                  Recency ranking:{' '}
                  {preview.team.values.recency_ranking_enabled
                    ? `Enabled (half-life ${String(preview.team.values.rank_half_life_days)} days)`
                    : 'Off'}
                </p>
              </div>
            )
          })()}

        {preview.kind === 'ai_summary' && (
          <div className="space-y-1">
            <p className="font-medium">
              AI summary: {preview.team.values.enabled ? 'Enabled' : 'Disabled'}
            </p>
            <p className="text-muted-foreground text-xs">
              Style: {preview.team.values.style} · Reads top{' '}
              {String(preview.team.values.top_n)} results · Max{' '}
              {String(preview.team.values.max_output_tokens)} tokens
            </p>
          </div>
        )}

        {preview.kind === 'freshness' && (
          <div className="space-y-1">
            <p className="font-medium">
              Evaluation interval:{' '}
              {describeInterval(preview.team.interval_seconds)}
            </p>
            <p className="text-muted-foreground text-xs">
              Clear stale flags on use:{' '}
              {preview.team.reversibility_enabled ? 'Enabled' : 'Disabled'}
            </p>
          </div>
        )}

        {preview.kind === 'email' && (
          <div className="space-y-1">
            <p className="font-medium">
              Provider: {preview.team.provider_type ?? 'Configured'}
            </p>
            <p className="text-muted-foreground text-xs">
              From:{' '}
              {preview.team.from_address ?? preview.team.effective_from_address}
              {preview.team.has_credential
                ? ' · Stored credential copied on server'
                : ''}
            </p>
          </div>
        )}
      </div>

      {organizationHasValue && (
        <ReplaceWarning
          message="Your organization already has a value for this setting. Confirming will overwrite it."
          replaceExisting={replaceExisting}
          onReplaceChange={onReplaceChange}
        />
      )}
    </div>
  )
}

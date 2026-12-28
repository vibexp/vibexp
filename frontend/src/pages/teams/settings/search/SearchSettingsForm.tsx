import { ChevronDown, Info, RotateCcw } from 'lucide-react'
import { type ReactNode, useCallback, useEffect, useState } from 'react'

import { LoadingSpinner } from '@/components/LoadingSpinner'
import { PageHeader } from '@/components/PageHeader'
import {
  ReadOnlyReason,
  SettingSourceBadge,
  TeamLegacySettingsNotice,
} from '@/components/settings/SettingSource'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { canOverride, resetLabel, resetTarget } from '@/lib/settingInheritance'
import type {
  SearchSettingsApi,
  SearchSettingsView,
} from '@/services/searchSettingsApi'

import {
  describeValues,
  detectPreset,
  NUMERIC_FIELDS,
  type NumericField,
  RANKING_PRESETS,
  type RankingForm,
  type RankingPresetId,
  sameValues,
  toForm,
  toValues,
  validate,
} from './searchRankingPresets'

// ---------------------------------------------------------------------------
// Ranking-profile card
// ---------------------------------------------------------------------------

interface ProfileCardProps {
  selectedPreset: RankingPresetId
  canEdit: boolean
  busy: boolean
  describedBy?: string
  sourceBadge: ReactNode
  readOnlyReason: ReactNode
  audience: string
  onSelect: (presetId: RankingPresetId) => void
}

function ProfileCard({
  selectedPreset,
  canEdit,
  busy,
  describedBy,
  sourceBadge,
  readOnlyReason,
  audience,
  onSelect,
}: Readonly<ProfileCardProps>) {
  const readOnly = !canEdit
  const blockReadOnlyKey = (event: React.KeyboardEvent) => {
    if (
      readOnly &&
      [
        ' ',
        'Enter',
        'ArrowUp',
        'ArrowDown',
        'ArrowLeft',
        'ArrowRight',
      ].includes(event.key)
    ) {
      event.preventDefault()
    }
  }
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>Ranking profile</CardTitle>
          {sourceBadge}
        </div>
        <CardDescription>
          Applies to {audience}, in the web app and in any MCP-connected AI
          tool.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {readOnlyReason}

        <fieldset
          className="space-y-3"
          disabled={busy}
          aria-disabled={readOnly || busy || undefined}
          aria-describedby={describedBy}
          aria-label="Ranking profile"
        >
          {RANKING_PRESETS.map(preset => (
            <div
              key={preset.id}
              className="flex items-start gap-3 rounded-md border p-3"
            >
              <input
                type="radio"
                id={`preset-${preset.id}`}
                name="ranking-preset"
                className="mt-1"
                value={preset.id}
                checked={selectedPreset === preset.id}
                aria-disabled={readOnly || undefined}
                aria-describedby={describedBy}
                onClick={e => {
                  if (readOnly) e.preventDefault()
                }}
                onKeyDown={blockReadOnlyKey}
                onChange={() => {
                  if (!readOnly) onSelect(preset.id)
                }}
              />
              <div className="space-y-1">
                <Label
                  htmlFor={`preset-${preset.id}`}
                  className="block cursor-pointer text-sm font-medium"
                >
                  {preset.label}
                </Label>
                <p className="text-muted-foreground text-sm">
                  {preset.description}
                </p>
              </div>
            </div>
          ))}

          {/* Custom is derived, never chosen: it is what the profile *is* when
              the numbers match no preset. Selecting it directly would mean
              nothing, so this radio only reports state. */}
          <div className="flex items-start gap-3 rounded-md border border-dashed p-3">
            <input
              type="radio"
              id="preset-custom"
              name="ranking-preset"
              className="mt-1"
              value="custom"
              checked={selectedPreset === 'custom'}
              readOnly
              disabled
            />
            <div className="space-y-1">
              <Label
                htmlFor="preset-custom"
                className="block text-sm font-medium"
              >
                Custom
              </Label>
              <p className="text-muted-foreground text-sm">
                Selected automatically when the weights below match no preset.
              </p>
            </div>
          </div>
        </fieldset>
      </CardContent>
    </Card>
  )
}

// ---------------------------------------------------------------------------
// Advanced disclosure
// ---------------------------------------------------------------------------

interface AdvancedCardProps {
  form: RankingForm
  candidateCap: number | null
  canEdit: boolean
  busy: boolean
  describedBy?: string
  validationError: string | null
  onNumericChange: (key: NumericField, value: string) => void
}

function AdvancedCard({
  form,
  candidateCap,
  canEdit,
  busy,
  describedBy,
  validationError,
  onNumericChange,
}: Readonly<AdvancedCardProps>) {
  const [open, setOpen] = useState(false)
  const readOnly = !canEdit

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <Card>
        <CardHeader>
          <CollapsibleTrigger className="flex w-full items-center justify-between gap-2 text-left">
            <span>
              <CardTitle>Advanced</CardTitle>
              <CardDescription className="mt-1">
                Raw weights and decay half-life. The three weights are
                normalized by their sum, so only their ratio matters.
              </CardDescription>
            </span>
            <ChevronDown
              className={`text-muted-foreground size-4 shrink-0 transition-transform ${
                open ? 'rotate-180' : ''
              }`}
            />
          </CollapsibleTrigger>
        </CardHeader>
        <CollapsibleContent>
          <CardContent className="space-y-4">
            {form.recency_ranking_enabled ? (
              <Alert>
                <Info className="size-4" />
                <AlertTitle>Pagination is capped</AlertTitle>
                <AlertDescription>
                  With recency ranking enabled, search re-ranks the top{' '}
                  {candidateCap === null ? '' : `${String(candidateCap)} `}
                  matches — results beyond that aren&apos;t reachable via
                  pagination.
                </AlertDescription>
              </Alert>
            ) : (
              <p className="text-muted-foreground text-sm">
                Recency ranking is off, so these values are stored but do not
                affect ordering. They are kept so switching a recency preset
                back on restores your tuning.
              </p>
            )}

            <fieldset
              className="grid gap-4 sm:grid-cols-2"
              disabled={busy}
              aria-disabled={readOnly || busy || undefined}
              aria-describedby={describedBy}
              aria-label="Advanced search weights"
            >
              {NUMERIC_FIELDS.map(field => (
                <div key={field.key} className="space-y-1">
                  <Label htmlFor={field.key}>{field.label}</Label>
                  <Input
                    id={field.key}
                    type="number"
                    min={0}
                    step={field.step}
                    value={form[field.key]}
                    readOnly={readOnly}
                    aria-disabled={readOnly || undefined}
                    aria-describedby={describedBy}
                    className={
                      readOnly ? 'bg-muted/50 cursor-default' : undefined
                    }
                    onChange={e => {
                      if (!readOnly) onNumericChange(field.key, e.target.value)
                    }}
                  />
                  <p className="text-muted-foreground text-xs">{field.hint}</p>
                </div>
              ))}
            </fieldset>

            {validationError && (
              <Alert variant="destructive">
                <AlertTitle>Invalid values</AlertTitle>
                <AlertDescription>{validationError}</AlertDescription>
              </Alert>
            )}
          </CardContent>
        </CollapsibleContent>
      </Card>
    </Collapsible>
  )
}

// ---------------------------------------------------------------------------
// Save / reset footer
// ---------------------------------------------------------------------------

interface ActionFooterProps {
  settings: SearchSettingsView
  hasOverride: boolean
  hasChanges: boolean
  showSave: boolean
  canSave: boolean
  saving: boolean
  resetting: boolean
  busy: boolean
  onSave: () => void
  onReset: () => void
}

function ActionFooter({
  settings,
  hasOverride,
  hasChanges,
  showSave,
  canSave,
  saving,
  resetting,
  busy,
  onSave,
  onReset,
}: Readonly<ActionFooterProps>) {
  return (
    <Card>
      <CardContent className="flex flex-wrap items-center justify-between gap-3 pt-4">
        <div className="text-muted-foreground space-y-1 text-sm">
          {showSave && hasChanges && <p>You have unsaved changes.</p>}
          {hasOverride && (
            <p>
              Reset would restore {resetTarget(settings)}:{' '}
              {describeValues(
                settings.organization_defaults ?? settings.instance_defaults
              )}
              .
            </p>
          )}
        </div>
        <div className="flex gap-2">
          {hasOverride && (
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={onReset}
            >
              <RotateCcw className="mr-2 size-4" />
              {resetting ? 'Resetting…' : resetLabel(settings)}
            </Button>
          )}
          {showSave && (
            <Button size="sm" disabled={!canSave} onClick={onSave}>
              {saving ? 'Saving…' : 'Save changes'}
            </Button>
          )}
        </div>
      </CardContent>
    </Card>
  )
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

interface SearchSettingsFormProps {
  /** Must be referentially stable: a new object loads the settings again. */
  api: SearchSettingsApi
  /** The `source` that says the settings are the owner's own. */
  ownSource: 'team' | 'organization'
  canEdit: boolean
  description: string
  /** Who the ranking applies to, e.g. "everyone in this team". */
  audience: string
  /** Team settings are read-only and legacy (#2003); only resetting stays enabled. */
  readOnlyLegacy?: boolean
  /** Optional banner rendered directly under the page header (#2001). */
  notice?: ReactNode
}

/** The search ranking form of a team or an organization, page title included. */
export function SearchSettingsForm({
  api,
  ownSource,
  canEdit,
  description,
  audience,
  readOnlyLegacy = false,
  notice,
}: Readonly<SearchSettingsFormProps>) {
  const [settings, setSettings] = useState<SearchSettingsView | null>(null)
  const [form, setForm] = useState<RankingForm | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [resetting, setResetting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [successMessage, setSuccessMessage] = useState<string | null>(null)

  /**
   * Fetches the settings, reporting whether it succeeded.
   *
   * `silent` refetches without swapping the page for the loading spinner. That
   * matters after a reset: the full-page spinner would unmount the Advanced
   * disclosure and silently collapse it under a user who had it open.
   */
  const load = useCallback(
    async (silent = false): Promise<boolean> => {
      try {
        if (!silent) setLoading(true)
        setError(null)
        const response = await api.get()
        setSettings(response)
        setForm(toForm(response.values))
        return true
      } catch (err) {
        setError(
          err instanceof Error ? err.message : 'Failed to load search settings'
        )
        return false
      } finally {
        if (!silent) setLoading(false)
      }
    },
    [api]
  )

  useEffect(() => {
    void load()
  }, [load])

  const selectPreset = (presetId: RankingPresetId) => {
    const preset = RANKING_PRESETS.find(p => p.id === presetId)
    if (!preset) return
    setSuccessMessage(null)
    setForm(prev => {
      if (!prev) return prev
      // "Relevance only" only flips the switch — the weights are irrelevant
      // while recency ranking is off, so the owner's tuning survives a round
      // trip through it.
      if (!preset.values) return { ...prev, recency_ranking_enabled: false }
      return toForm(preset.values)
    })
  }

  const handleNumericChange = (key: NumericField, value: string) => {
    setSuccessMessage(null)
    setForm(prev => (prev ? { ...prev, [key]: value } : prev))
  }

  const handleSave = async () => {
    if (!form) return
    try {
      setSaving(true)
      setError(null)
      setSuccessMessage(null)
      const updated = await api.update(toValues(form))
      setSettings(updated)
      setForm(toForm(updated.values))
      setSuccessMessage('Search ranking settings saved.')
    } catch (err) {
      setError(
        err instanceof Error ? err.message : 'Failed to save search settings'
      )
    } finally {
      setSaving(false)
    }
  }

  const handleReset = async () => {
    if (!settings) return
    try {
      setResetting(true)
      setError(null)
      setSuccessMessage(null)
      await api.reset()
      // Only claim success once the refetch confirms it — otherwise the page
      // would show a green "reset" banner beside the red refetch error while
      // still displaying the now-stale profile.
      if (await load(true)) {
        setSuccessMessage(`Reset to ${resetTarget(settings)}.`)
      }
    } catch (err) {
      setError(
        err instanceof Error ? err.message : 'Failed to reset search settings'
      )
    } finally {
      setResetting(false)
    }
  }

  const header = (
    <PageHeader title="Search Settings" description={description} />
  )

  if (loading) {
    return (
      <div className="space-y-6">
        {header}
        <div className="flex justify-center py-12">
          <LoadingSpinner size="lg" />
        </div>
      </div>
    )
  }

  const errorAlert = error && (
    <Alert variant="destructive">
      <AlertTitle>Error</AlertTitle>
      <AlertDescription>{error}</AlertDescription>
    </Alert>
  )

  if (!settings || !form) {
    return (
      <div className="space-y-6">
        {header}
        {errorAlert}
      </div>
    )
  }

  const currentValues = toValues(form)
  const validationError = validate(form)
  const hasChanges = !sameValues(currentValues, settings.values)
  const busy = saving || resetting
  const isOwn = settings.source === ownSource
  const canChange = !readOnlyLegacy && canEdit && canOverride(settings)
  const canReset = canEdit && isOwn && (canChange || readOnlyLegacy)
  const noticeId = readOnlyLegacy ? 'search-legacy-notice' : undefined

  return (
    <div className="space-y-6">
      {header}
      {readOnlyLegacy && (
        <TeamLegacySettingsNotice
          id={noticeId}
          hasOwnValue={isOwn}
          inUse={canOverride(settings)}
          organizationPath="/organization/settings/search"
          organizationLabel="organization search settings"
        />
      )}
      {notice}
      {errorAlert}

      {successMessage && (
        <Alert>
          <AlertTitle>Saved</AlertTitle>
          <AlertDescription>{successMessage}</AlertDescription>
        </Alert>
      )}

      <ProfileCard
        selectedPreset={detectPreset(currentValues)}
        canEdit={canChange}
        busy={busy}
        describedBy={noticeId}
        sourceBadge={
          <SettingSourceBadge source={settings.source} ownSource={ownSource} />
        }
        readOnlyReason={
          readOnlyLegacy ? null : (
            <ReadOnlyReason
              canEdit={canEdit}
              overrideAllowed={canOverride(settings)}
            />
          )
        }
        audience={audience}
        onSelect={selectPreset}
      />

      <AdvancedCard
        form={form}
        candidateCap={settings.rank_candidate_cap}
        canEdit={canChange}
        busy={busy}
        describedBy={noticeId}
        validationError={validationError}
        onNumericChange={handleNumericChange}
      />

      {(canChange || canReset) && (
        <ActionFooter
          settings={settings}
          hasOverride={isOwn}
          hasChanges={hasChanges}
          showSave={canChange}
          canSave={!busy && hasChanges && validationError === null}
          saving={saving}
          resetting={resetting}
          busy={busy}
          onSave={() => {
            void handleSave()
          }}
          onReset={() => {
            void handleReset()
          }}
        />
      )}
    </div>
  )
}

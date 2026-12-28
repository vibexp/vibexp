import { RotateCcw, Sparkles } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'

import {
  ReadOnlyReason,
  SettingSourceBadge,
  TeamLegacySettingsNotice,
} from '@/components/settings/SettingSource'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { canOverride, resetLabel, resetTarget } from '@/lib/settingInheritance'
import type {
  AISummarySettingsApi,
  AISummarySettingsView,
} from '@/services/aiSummarySettingsApi'
import type { ModelProviderResponse } from '@/services/modelProviderService'

import {
  AI_SUMMARY_STYLES,
  type AISummaryForm,
  type AISummaryStyle,
  clampMaxOutputTokens,
  clampTopN,
  describeValues,
  MAX_OUTPUT_TOKENS_MAX,
  sameValues,
  toForm,
  TOP_N_MAX,
  toValues,
  validate,
} from './aiSummaryForm'

const selectClass =
  'border-input bg-background focus-visible:ring-ring h-9 w-full rounded-md border px-3 py-1 text-sm focus-visible:ring-1 focus-visible:outline-none'

// Native <select> rather than the Radix one: it needs no jsdom layout shims and
// stays safe if this card is ever rendered inside a Dialog.
const DEFAULT_PROVIDER = ''

/** What the card says about whose settings these are. */
export interface AiSummaryTexts {
  description: string
  /** Under the switch. */
  enableHint: string
  /** The badge when the settings are the owner's own. */
  customized: string
  /** The option that names no provider, e.g. "Team default". */
  defaultProvider: string
}

interface FieldsProps {
  form: AISummaryForm
  providers: ModelProviderResponse[]
  readOnly: boolean
  busy: boolean
  describedBy?: string
  texts: AiSummaryTexts
  onChange: (patch: Partial<AISummaryForm>) => void
}

function AiSummaryFields({
  form,
  providers,
  readOnly,
  busy,
  describedBy,
  texts,
  onChange,
}: Readonly<FieldsProps>) {
  const blockSelectKey = (event: React.KeyboardEvent) => {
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
    <fieldset
      className="space-y-4"
      disabled={busy}
      aria-disabled={readOnly || busy || undefined}
      aria-describedby={describedBy}
      aria-label="AI Summary settings"
    >
      <div className="flex items-center justify-between gap-3 rounded-md border p-3">
        <div className="space-y-1">
          <Label htmlFor="ai-summary-enabled">Enable AI Summary</Label>
          <p className="text-muted-foreground text-xs">{texts.enableHint}</p>
        </div>
        <Switch
          id="ai-summary-enabled"
          checked={form.enabled}
          disabled={busy}
          aria-disabled={readOnly || undefined}
          aria-describedby={describedBy}
          onClick={e => {
            if (readOnly) e.preventDefault()
          }}
          onCheckedChange={checked => {
            if (!readOnly) onChange({ enabled: checked })
          }}
        />
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-1">
          <Label htmlFor="ai-summary-provider">Provider</Label>
          <select
            id="ai-summary-provider"
            className={`${selectClass}${readOnly ? ' bg-muted/50 cursor-default' : ''}`}
            value={form.model_provider_id ?? DEFAULT_PROVIDER}
            aria-disabled={readOnly || undefined}
            aria-describedby={describedBy}
            onMouseDown={e => {
              if (readOnly) e.preventDefault()
            }}
            onKeyDown={blockSelectKey}
            onChange={e => {
              if (!readOnly) {
                onChange({ model_provider_id: e.target.value || null })
              }
            }}
          >
            <option value={DEFAULT_PROVIDER}>{texts.defaultProvider}</option>
            {providers.map(provider => (
              <option key={provider.id} value={provider.id}>
                {provider.name} — {provider.model}
              </option>
            ))}
          </select>
          <p className="text-muted-foreground text-xs">
            Each provider uses the one model it is configured with.
          </p>
        </div>

        <div className="space-y-1">
          <Label htmlFor="ai-summary-style">Style</Label>
          <select
            id="ai-summary-style"
            className={`${selectClass}${readOnly ? ' bg-muted/50 cursor-default' : ''}`}
            value={form.style}
            aria-disabled={readOnly || undefined}
            aria-describedby={describedBy}
            onMouseDown={e => {
              if (readOnly) e.preventDefault()
            }}
            onKeyDown={blockSelectKey}
            onChange={e => {
              if (!readOnly) {
                onChange({ style: e.target.value as AISummaryStyle })
              }
            }}
          >
            {AI_SUMMARY_STYLES.map(style => (
              <option key={style.id} value={style.id}>
                {style.label}
              </option>
            ))}
          </select>
        </div>

        <div className="space-y-1">
          <Label htmlFor="ai-summary-top-n">Results to read</Label>
          <Input
            id="ai-summary-top-n"
            type="number"
            min={1}
            max={TOP_N_MAX}
            step={1}
            value={form.top_n}
            readOnly={readOnly}
            aria-disabled={readOnly || undefined}
            aria-describedby={describedBy}
            className={readOnly ? 'bg-muted/50 cursor-default' : undefined}
            onChange={e => {
              if (!readOnly) onChange({ top_n: clampTopN(e.target.value) })
            }}
          />
          <p className="text-muted-foreground text-xs">
            How many top-ranked results the summary reads (1–{TOP_N_MAX}).
          </p>
        </div>

        <div className="space-y-1">
          <Label htmlFor="ai-summary-max-tokens">
            Response length (tokens)
          </Label>
          <Input
            id="ai-summary-max-tokens"
            type="number"
            min={1}
            max={MAX_OUTPUT_TOKENS_MAX}
            step={1}
            value={form.max_output_tokens}
            readOnly={readOnly}
            aria-disabled={readOnly || undefined}
            aria-describedby={describedBy}
            className={readOnly ? 'bg-muted/50 cursor-default' : undefined}
            onChange={e => {
              if (!readOnly) {
                onChange({
                  max_output_tokens: clampMaxOutputTokens(e.target.value),
                })
              }
            }}
          />
          <p className="text-muted-foreground text-xs">
            Upper bound on how much the summary may write (1–
            {MAX_OUTPUT_TOKENS_MAX}).
          </p>
        </div>
      </div>
    </fieldset>
  )
}

interface AiSummaryActionBarProps {
  settings: AISummarySettingsView
  isOwn: boolean
  canChange: boolean
  canReset: boolean
  hasChanges: boolean
  busy: boolean
  saving: boolean
  resetting: boolean
  validationError: string | null
  providerName: (id: string | null) => string
  onReset: () => void
  onSave: () => void
}

function AiSummaryActionBar({
  settings,
  isOwn,
  canChange,
  canReset,
  hasChanges,
  busy,
  saving,
  resetting,
  validationError,
  providerName,
  onReset,
  onSave,
}: Readonly<AiSummaryActionBarProps>) {
  if (!canChange && !canReset) return null
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
      <div className="text-muted-foreground space-y-1 text-sm">
        {canChange && hasChanges && <p>You have unsaved changes.</p>}
        {isOwn && (
          <p>
            Reset would restore {resetTarget(settings)}:{' '}
            {describeValues(
              settings.organization_defaults ?? settings.instance_defaults,
              providerName
            )}
            .
          </p>
        )}
      </div>
      <div className="flex gap-2">
        {canReset && (
          <Button variant="outline" size="sm" disabled={busy} onClick={onReset}>
            <RotateCcw className="mr-2 size-4" />
            {resetting ? 'Resetting…' : resetLabel(settings)}
          </Button>
        )}
        {canChange && (
          <Button
            size="sm"
            disabled={busy || !hasChanges || validationError !== null}
            onClick={onSave}
          >
            {saving ? 'Saving…' : 'Save changes'}
          </Button>
        )}
      </div>
    </div>
  )
}

interface AiSummaryCardProps {
  /** Must be referentially stable: a new object loads the settings again. */
  api: AISummarySettingsApi
  /** The `source` that says the settings are the owner's own. */
  ownSource: 'team' | 'organization'
  canEdit: boolean
  /** The providers the summary may name. */
  providers: ModelProviderResponse[]
  /** Bumped by the page after a provider is added, updated or deleted. */
  reloadKey?: number
  /** Shown while no model provider can be used. */
  unavailableHint?: string
  /** Team settings are read-only and legacy (#2003); only resetting stays enabled. */
  readOnlyLegacy?: boolean
  texts: AiSummaryTexts
}

/** The AI Summary profile (#1077) of a team or an organization. */
export function AiSummaryCard({
  api,
  ownSource,
  canEdit,
  providers,
  reloadKey,
  unavailableHint = 'AI Summary needs a model provider. Add one above, then come back here to turn it on.',
  readOnlyLegacy = false,
  texts,
}: Readonly<AiSummaryCardProps>) {
  const { handleError } = useErrorHandler()

  const [settings, setSettings] = useState<AISummarySettingsView | null>(null)
  const [form, setForm] = useState<AISummaryForm | null>(null)
  const [saving, setSaving] = useState(false)
  const [resetting, setResetting] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [successMessage, setSuccessMessage] = useState<string | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  // Guards against a slow response for an older reload overwriting a newer one.
  const loadSeq = useRef(0)

  const load = useCallback(async (): Promise<boolean> => {
    const seq = ++loadSeq.current
    try {
      const response = await api.get()
      if (seq !== loadSeq.current) return false
      setSettings(response)
      setForm(toForm(response.values))
      setLoadFailed(false)
      return true
    } catch (error) {
      if (seq === loadSeq.current) {
        setLoadFailed(true)
        handleError(error, 'Failed to load AI Summary settings')
      }
      return false
    }
  }, [api, handleError])

  useEffect(() => {
    void load()
  }, [load, reloadKey])

  if ((!settings || !form) && loadFailed) {
    return (
      <Card data-testid="ai-summary-load-failed">
        <CardContent className="text-muted-foreground p-6 text-sm">
          Couldn&apos;t load the AI Summary settings. Reload the page to try
          again.
        </CardContent>
      </Card>
    )
  }

  if (!settings || !form) {
    return (
      <Card data-testid="ai-summary-loading">
        <CardContent className="space-y-3 p-6">
          <Skeleton className="h-6 w-40" />
          <Skeleton className="h-10 w-full" />
        </CardContent>
      </Card>
    )
  }

  const providerName = (id: string | null) =>
    providers.find(p => p.id === id)?.name ??
    `${texts.defaultProvider.toLowerCase()} provider`

  const handleChange = (patch: Partial<AISummaryForm>) => {
    setSuccessMessage(null)
    setForm(prev => (prev ? { ...prev, ...patch } : prev))
  }

  const handleSave = async () => {
    try {
      setSaving(true)
      setSaveError(null)
      setSuccessMessage(null)
      const updated = await api.update(toValues(form))
      setSettings(updated)
      setForm(toForm(updated.values))
      setSuccessMessage('AI Summary settings saved.')
    } catch (error) {
      // The form keeps the user's edits so they can correct and retry.
      setSaveError(
        error instanceof Error
          ? error.message
          : 'Failed to save AI Summary settings'
      )
    } finally {
      setSaving(false)
    }
  }

  const handleReset = async () => {
    try {
      setResetting(true)
      setSaveError(null)
      setSuccessMessage(null)
      await api.reset()
      if (await load()) {
        setSuccessMessage(`Reset to ${resetTarget(settings)}.`)
      }
    } catch (error) {
      setSaveError(
        error instanceof Error
          ? error.message
          : 'Failed to reset AI Summary settings'
      )
    } finally {
      setResetting(false)
    }
  }

  const canChange = !readOnlyLegacy && canEdit && canOverride(settings)
  const isOwn = settings.source === ownSource
  const canReset = canEdit && isOwn && (canChange || readOnlyLegacy)
  const busy = saving || resetting
  const validationError = validate(form)
  const hasChanges = !sameValues(toValues(form), settings.values)
  const noticeId = readOnlyLegacy ? 'ai-summary-legacy-notice' : undefined

  return (
    <Card data-testid="ai-summary-settings">
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2">
            <Sparkles className="size-4" />
            AI Summary
          </CardTitle>
          {isOwn && !readOnlyLegacy ? (
            <Badge variant="secondary">{texts.customized}</Badge>
          ) : (
            <SettingSourceBadge
              source={settings.source}
              ownSource={ownSource}
            />
          )}
        </div>
        <CardDescription>{texts.description}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {readOnlyLegacy && (
          <TeamLegacySettingsNotice
            id={noticeId}
            hasOwnValue={isOwn}
            inUse={canOverride(settings)}
            organizationPath="/organization/settings/ai-summary"
            organizationLabel="organization AI summary settings"
          />
        )}
        {!settings.available ? (
          <p
            className="text-muted-foreground text-sm"
            data-testid="ai-summary-unavailable"
          >
            {unavailableHint}
          </p>
        ) : (
          <>
            {!readOnlyLegacy && (
              <ReadOnlyReason
                canEdit={canEdit}
                overrideAllowed={canOverride(settings)}
              />
            )}
            <AiSummaryFields
              form={form}
              providers={providers}
              readOnly={!canChange}
              busy={busy}
              describedBy={noticeId}
              texts={texts}
              onChange={handleChange}
            />
            {validationError && (
              <Alert variant="destructive">
                <AlertTitle>Invalid values</AlertTitle>
                <AlertDescription>{validationError}</AlertDescription>
              </Alert>
            )}
            {saveError && (
              <Alert variant="destructive">
                <AlertTitle>Error</AlertTitle>
                <AlertDescription>{saveError}</AlertDescription>
              </Alert>
            )}
            {successMessage && (
              <Alert>
                <AlertTitle>Saved</AlertTitle>
                <AlertDescription>{successMessage}</AlertDescription>
              </Alert>
            )}
            <AiSummaryActionBar
              settings={settings}
              isOwn={isOwn}
              canChange={canChange}
              canReset={canReset}
              hasChanges={hasChanges}
              busy={busy}
              saving={saving}
              resetting={resetting}
              validationError={validationError}
              providerName={providerName}
              onReset={() => {
                void handleReset()
              }}
              onSave={() => {
                void handleSave()
              }}
            />
          </>
        )}
      </CardContent>
    </Card>
  )
}

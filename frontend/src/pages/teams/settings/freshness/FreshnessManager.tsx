import { RotateCcw } from 'lucide-react'
import { type ReactNode, useCallback, useEffect, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { LoadingSpinner } from '@/components/LoadingSpinner'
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
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { canOverride, resetLabel, resetTarget } from '@/lib/settingInheritance'
import { toast } from '@/lib/toast'
import type {
  FreshnessRulesView,
  FreshnessRuleView,
  FreshnessSettingsApi,
  FreshnessSettingsView,
} from '@/services/freshnessSettingsApi'
import type { Project } from '@/services/projectService'

import {
  DEFAULT_INTERVAL_SECONDS,
  describeInterval,
  emptyRuleForm,
  formToRequest,
  INTERVAL_PRESETS,
  type RuleFormValues,
  ruleToForm,
} from './freshnessOptions'
import {
  FreshnessRuleDialog,
  type OrganizationFreshnessTargets,
} from './FreshnessRuleDialog'
import { FreshnessRulesSection } from './FreshnessRulesSection'

const errorMessage = (error: unknown, fallback: string): string =>
  error instanceof Error ? error.message : fallback

// ---------------------------------------------------------------------------
// Evaluation card (interval + reversibility)
// ---------------------------------------------------------------------------

interface EvaluationCardProps {
  settings: FreshnessSettingsView
  hasOverride: boolean
  sourceBadge: ReactNode
  readOnlyReason: ReactNode
  describedBy?: string
  intervalSeconds: number
  reversibility: boolean
  canEdit: boolean
  canReset: boolean
  saving: boolean
  resetting: boolean
  hasChanges: boolean
  onIntervalChange: (seconds: number) => void
  onReversibilityChange: (enabled: boolean) => void
  onSave: () => void
  onReset: () => void
}

function EvaluationCard({
  settings,
  hasOverride,
  sourceBadge,
  readOnlyReason,
  describedBy,
  intervalSeconds,
  reversibility,
  canEdit,
  canReset,
  saving,
  resetting,
  hasChanges,
  onIntervalChange,
  onReversibilityChange,
  onSave,
  onReset,
}: Readonly<EvaluationCardProps>) {
  const busy = saving || resetting
  const target = settings.organization_defaults ?? settings.defaults
  const defaultStaleFlags = target.reversibility_enabled
    ? 'stale flags cleared on use'
    : 'stale flags kept until the next run'
  // An owner whose stored interval came from the API directly may match no
  // preset. Showing it as an extra option preserves it instead of silently
  // rounding the configuration to the nearest preset on first save.
  //
  // Keyed on the STORED value, not the current selection: keying on the latter
  // would drop the option the moment the user picked a preset, leaving no
  // control that could restore the original cadence.
  const stored = settings.interval_seconds
  const presets = INTERVAL_PRESETS.some(p => p.seconds === stored)
    ? INTERVAL_PRESETS
    : [
        ...INTERVAL_PRESETS,
        { seconds: stored, label: describeInterval(stored) },
      ]

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>Evaluation</CardTitle>
          {sourceBadge}
        </div>
        <CardDescription>
          How often the rules below run, and whether using a resource clears its
          stale flag.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {readOnlyReason}

        <fieldset
          className="space-y-3"
          disabled={busy}
          aria-disabled={!canEdit || busy || undefined}
          aria-describedby={describedBy}
          aria-label="Evaluation interval"
        >
          <legend className="text-sm font-medium">Run rules</legend>
          {presets.map(preset => (
            <div key={preset.seconds} className="flex items-center gap-3">
              <input
                type="radio"
                id={`interval-${String(preset.seconds)}`}
                name="freshness-interval"
                value={preset.seconds}
                checked={intervalSeconds === preset.seconds}
                aria-disabled={!canEdit || undefined}
                aria-describedby={describedBy}
                onClick={e => {
                  if (!canEdit) e.preventDefault()
                }}
                onKeyDown={e => {
                  if (
                    !canEdit &&
                    [
                      ' ',
                      'Enter',
                      'ArrowUp',
                      'ArrowDown',
                      'ArrowLeft',
                      'ArrowRight',
                    ].includes(e.key)
                  ) {
                    e.preventDefault()
                  }
                }}
                onChange={() => {
                  if (canEdit) onIntervalChange(preset.seconds)
                }}
              />
              <Label
                htmlFor={`interval-${String(preset.seconds)}`}
                className="cursor-pointer text-sm font-normal"
              >
                {preset.label}
              </Label>
            </div>
          ))}
        </fieldset>

        <div className="flex items-center justify-between rounded-md border p-3">
          <div className="space-y-0.5">
            <Label htmlFor="reversibility">Clear stale flags on use</Label>
            <p className="text-muted-foreground text-sm">
              When on, opening or editing a stale resource marks it fresh again.
            </p>
          </div>
          <Switch
            id="reversibility"
            checked={reversibility}
            disabled={busy}
            aria-disabled={!canEdit || undefined}
            aria-describedby={describedBy}
            onClick={e => {
              if (!canEdit) e.preventDefault()
            }}
            onCheckedChange={checked => {
              if (canEdit) onReversibilityChange(checked)
            }}
          />
        </div>

        {(canEdit || canReset) && (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-muted-foreground text-sm">
              {hasOverride
                ? `Reset would restore ${resetTarget(settings)}: ${describeInterval(
                    target.interval_seconds
                  ).toLowerCase()} evaluation and ${defaultStaleFlags}.`
                : ''}
            </p>
            <div className="flex gap-2">
              {canReset && (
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
              {canEdit && (
                <Button
                  size="sm"
                  disabled={busy || !hasChanges}
                  onClick={onSave}
                >
                  {saving ? 'Saving…' : 'Save evaluation settings'}
                </Button>
              )}
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

interface FreshnessManagerProps {
  /** Must be referentially stable: a new object loads everything again. */
  api: FreshnessSettingsApi
  /** The `source` that says the settings are the owner's own. */
  ownSource: 'team' | 'organization'
  canEdit: boolean
  /** The projects a rule can name, or null when its rules cannot name one. */
  projects: Project[] | null
  /** Shared teams and projects for organization rule targets (#2002). */
  organizationTargets?: OrganizationFreshnessTargets
  /** Extra action rendered in the Rules section header (e.g. copy rules from a team). */
  rulesHeaderAction?: ReactNode
  /** What the rules apply to, under their heading. */
  rulesDescription: string
  /** Team settings are read-only and legacy (#2003); only removing stays enabled. */
  readOnlyLegacy?: boolean
}

/**
 * Freshness settings and rules (#736, epic #726) of a team or an organization.
 * The page title is the caller's.
 *
 * Gating hides the write affordances rather than disabling them.
 */
export function FreshnessManager({
  api,
  ownSource,
  canEdit,
  projects,
  organizationTargets,
  rulesHeaderAction,
  rulesDescription,
  readOnlyLegacy = false,
}: Readonly<FreshnessManagerProps>) {
  const [settings, setSettings] = useState<FreshnessSettingsView | null>(null)
  const [ruleLists, setRuleLists] = useState<FreshnessRulesView>({
    rules: [],
    organization_rules: [],
  })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const [intervalSeconds, setIntervalSeconds] = useState(
    DEFAULT_INTERVAL_SECONDS
  )
  const [reversibility, setReversibility] = useState(true)
  const [savingSettings, setSavingSettings] = useState(false)
  const [resettingSettings, setResettingSettings] = useState(false)

  const [dialogOpen, setDialogOpen] = useState(false)
  const [editingRule, setEditingRule] = useState<FreshnessRuleView | null>(null)
  const [ruleForm, setRuleForm] = useState<RuleFormValues>(emptyRuleForm)
  const [savingRule, setSavingRule] = useState(false)
  const [ruleError, setRuleError] = useState<string | null>(null)
  const [ruleToDelete, setRuleToDelete] = useState<FreshnessRuleView | null>(
    null
  )
  const [deleting, setDeleting] = useState(false)

  const applySettings = (loaded: FreshnessSettingsView) => {
    setSettings(loaded)
    setIntervalSeconds(loaded.interval_seconds)
    setReversibility(loaded.reversibility_enabled)
  }

  /**
   * The initial load of both surfaces. It owns the full-page spinner, so it
   * runs once on mount and never again — see `refreshRules` for what a write
   * does instead.
   */
  const load = useCallback(async () => {
    try {
      setLoading(true)
      setError(null)
      const [loadedSettings, loadedRules] = await Promise.all([
        api.getSettings(),
        api.getRules(),
      ])
      applySettings(loadedSettings)
      setRuleLists(loadedRules)
    } catch (err) {
      setError(errorMessage(err, 'Failed to load freshness settings'))
    } finally {
      setLoading(false)
    }
  }, [api])

  /**
   * Refetches only the rules, which is all a rule write can have changed.
   *
   * Deliberately narrower than `load`: re-reading the settings here would call
   * `applySettings` and overwrite the evaluation form, silently discarding an
   * interval or reversibility change the user had made but not yet saved. It
   * also skips the loading flag, so the cards are not unmounted mid-edit.
   */
  const refreshRules = useCallback(async () => {
    try {
      setError(null)
      setRuleLists(await api.getRules())
    } catch (err) {
      setError(errorMessage(err, 'Failed to reload the rules'))
    }
  }, [api])

  useEffect(() => {
    void load()
  }, [load])

  const handleSaveSettings = async () => {
    try {
      setSavingSettings(true)
      setError(null)
      const updated = await api.updateSettings({
        interval_seconds: intervalSeconds,
        reversibility_enabled: reversibility,
      })
      applySettings(updated)
      toast.success('Freshness settings saved')
    } catch (err) {
      setError(errorMessage(err, 'Failed to save freshness settings'))
    } finally {
      setSavingSettings(false)
    }
  }

  /**
   * Drops the owner's settings so it inherits the instance defaults again.
   *
   * The refetch is what supplies the restored values, so success is only
   * claimed once it lands — otherwise a failed re-read would show a success
   * toast beside a stale form still displaying the overridden cadence.
   */
  const handleResetSettings = async () => {
    if (!settings) return
    try {
      setResettingSettings(true)
      setError(null)
      await api.resetSettings()
      applySettings(await api.getSettings())
      toast.success(`Reset to ${resetTarget(settings)}`)
    } catch (err) {
      setError(errorMessage(err, 'Failed to reset freshness settings'))
    } finally {
      setResettingSettings(false)
    }
  }

  const openCreate = () => {
    setEditingRule(null)
    setRuleForm(emptyRuleForm())
    setRuleError(null)
    setDialogOpen(true)
  }

  const openEdit = (rule: FreshnessRuleView) => {
    setEditingRule(rule)
    setRuleForm(ruleToForm(rule))
    setRuleError(null)
    setDialogOpen(true)
  }

  const handleSubmitRule = async () => {
    try {
      setSavingRule(true)
      setRuleError(null)
      const request = formToRequest(ruleForm, Boolean(organizationTargets))
      if (editingRule) {
        await api.updateRule(editingRule.id, request)
      } else {
        await api.createRule(request)
      }
      toast.success(editingRule ? 'Rule updated' : 'Rule created')
      setDialogOpen(false)
      await refreshRules()
    } catch (err) {
      // Kept in the dialog so the user can correct the field that was
      // rejected — closing it would discard everything they typed.
      setRuleError(errorMessage(err, 'Failed to save the rule'))
    } finally {
      setSavingRule(false)
    }
  }

  const handleDeleteRule = async () => {
    if (!ruleToDelete) return
    try {
      setDeleting(true)
      await api.deleteRule(ruleToDelete.id)
      toast.success('Rule deleted')
      await refreshRules()
    } catch (err) {
      setError(errorMessage(err, 'Failed to delete the rule'))
    } finally {
      setDeleting(false)
      setRuleToDelete(null)
    }
  }

  if (loading) {
    return (
      <div className="flex justify-center py-12">
        <LoadingSpinner size="lg" />
      </div>
    )
  }

  const errorAlert = error && (
    <Alert variant="destructive">
      <AlertTitle>Error</AlertTitle>
      <AlertDescription>{error}</AlertDescription>
    </Alert>
  )

  if (!settings) {
    return <div className="space-y-6">{errorAlert}</div>
  }

  const isOwnSettings = settings.source === ownSource
  const canChange = !readOnlyLegacy && canEdit && canOverride(settings)
  const canResetSettings =
    canEdit && isOwnSettings && (canChange || readOnlyLegacy)
  const { rules, organization_rules: organizationRules } = ruleLists
  const rulesInUse = canOverride(ruleLists)
  const canChangeRules = !readOnlyLegacy && canEdit && rulesInUse
  const projectNames = new Map(
    organizationTargets
      ? organizationTargets.projects.map(p => [p.id, p.name])
      : projects?.map(p => [p.id, p.name])
  )
  const teamNames = organizationTargets
    ? new Map(organizationTargets.teams.map(t => [t.id, t.name]))
    : undefined
  const hasSettingsChanges =
    intervalSeconds !== settings.interval_seconds ||
    reversibility !== settings.reversibility_enabled
  const hasOwnFreshness = isOwnSettings || rules.length > 0
  const noticeId = readOnlyLegacy ? 'freshness-legacy-notice' : undefined

  return (
    <div className="space-y-6">
      {readOnlyLegacy && (
        <TeamLegacySettingsNotice
          id={noticeId}
          hasOwnValue={hasOwnFreshness}
          inUse={canOverride(settings) && rulesInUse}
          organizationPath="/organization/settings/freshness"
          organizationLabel="organization freshness settings"
        />
      )}
      {errorAlert}

      <EvaluationCard
        settings={settings}
        hasOverride={isOwnSettings}
        intervalSeconds={intervalSeconds}
        reversibility={reversibility}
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
        canEdit={canChange}
        canReset={canResetSettings}
        saving={savingSettings}
        resetting={resettingSettings}
        hasChanges={hasSettingsChanges}
        onIntervalChange={setIntervalSeconds}
        onReversibilityChange={setReversibility}
        onSave={() => {
          void handleSaveSettings()
        }}
        onReset={() => {
          void handleResetSettings()
        }}
      />

      <FreshnessRulesSection
        rules={rules}
        organizationRules={organizationRules}
        rulesDescription={rulesDescription}
        rulesInUse={rulesInUse}
        canEdit={canEdit}
        canChangeRules={canChangeRules}
        readOnlyLegacy={readOnlyLegacy}
        ownSource={ownSource}
        projectNames={projectNames}
        teamNames={teamNames}
        rulesHeaderAction={rulesHeaderAction}
        onCreate={openCreate}
        onEdit={openEdit}
        onDelete={setRuleToDelete}
      />

      <FreshnessRuleDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        editing={editingRule !== null}
        form={ruleForm}
        onFormChange={setRuleForm}
        projects={projects}
        organizationTargets={organizationTargets}
        fallbackTarget={
          editingRule
            ? {
                teamId: editingRule.team_id,
                teamName: editingRule.team_name,
                projectId: editingRule.project_id,
                projectName: editingRule.project_name,
              }
            : null
        }
        submitting={savingRule}
        serverError={ruleError}
        onSubmit={() => {
          void handleSubmitRule()
        }}
      />

      <ConfirmDialog
        open={ruleToDelete !== null}
        onOpenChange={open => {
          if (!open) setRuleToDelete(null)
        }}
        title="Delete this rule?"
        description={
          rulesInUse && rules.length === 1 && organizationRules.length > 0
            ? "It is this team's last rule, so your organization's rules apply from then on. This cannot be undone."
            : 'Resources flagged only by this rule stop being marked stale. This cannot be undone.'
        }
        confirmLabel="Delete"
        variant="destructive"
        loading={deleting}
        onConfirm={handleDeleteRule}
      />
    </div>
  )
}

import { Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { toast } from '@/lib/toast'
import { describeRule } from '@/pages/teams/settings/freshness/freshnessOptions'
import {
  type FreshnessRuleView,
  teamFreshnessSettingsApi,
} from '@/services/freshnessSettingsApi'
import {
  type FreshnessRuleCopyWholeTeamTarget,
  organizationDefinitionsAndFreshnessService,
} from '@/services/organizationDefinitionsAndFreshnessService'
import { getErrorMessage } from '@/utils/errorHandling'

export interface CopyableFreshnessTeam {
  team_id: string
  team_name: string
  item_count: number
}

interface CopyFreshnessRulesDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizationId: string
  teams: CopyableFreshnessTeam[]
  projectNames: Map<string, string>
  onCopied: () => void | Promise<void>
}

function describeCopyRuleTarget(
  rule: FreshnessRuleView,
  wholeTeamTarget: FreshnessRuleCopyWholeTeamTarget
): string {
  if (rule.project_id !== null) {
    return ' — keeps project target'
  }
  return wholeTeamTarget === 'source_team'
    ? ' — scoped to this team'
    : ' — applies to all teams'
}

/**
 * Copies a shared team's freshness rules to the organization (#2002).
 *
 * Whole-team rules default to `source_team` ("This team only") so copying
 * never unexpectedly widens a rule across every team unless chosen.
 */
export function CopyFreshnessRulesDialog({
  open,
  onOpenChange,
  organizationId,
  teams,
  projectNames,
  onCopied,
}: Readonly<CopyFreshnessRulesDialogProps>) {
  const [sourceTeamId, setSourceTeamId] = useState('')
  const [wholeTeamTarget, setWholeTeamTarget] =
    useState<FreshnessRuleCopyWholeTeamTarget>('source_team')
  const [rules, setRules] = useState<FreshnessRuleView[] | null>(null)
  const [loadingRules, setLoadingRules] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (!open) {
      setSourceTeamId('')
      setWholeTeamTarget('source_team')
      setRules(null)
      setLoadError(null)
      return
    }
    if (teams.length === 1) {
      setSourceTeamId(teams[0].team_id)
    }
  }, [open, teams])

  useEffect(() => {
    if (!open || !sourceTeamId) {
      setRules(null)
      setLoadError(null)
      return
    }
    let cancelled = false
    setLoadingRules(true)
    setLoadError(null)
    teamFreshnessSettingsApi(sourceTeamId)
      .getRules()
      .then(result => {
        if (!cancelled) setRules(result.rules)
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setRules(null)
          setLoadError(getErrorMessage(error))
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingRules(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, sourceTeamId])

  const selectedTeam = teams.find(t => t.team_id === sourceTeamId)
  const canSubmit =
    Boolean(sourceTeamId) &&
    !loadingRules &&
    rules !== null &&
    rules.length > 0 &&
    !submitting

  const handleCopy = async () => {
    if (!sourceTeamId) return
    try {
      setSubmitting(true)
      const result =
        await organizationDefinitionsAndFreshnessService.copyFreshnessRulesFromTeam(
          organizationId,
          {
            source_team_id: sourceTeamId,
            whole_team_target: wholeTeamTarget,
          }
        )
      toast.success(
        `Copied ${String(result.rules.length)} freshness rule(s) to the organization`
      )
      onOpenChange(false)
      await onCopied()
    } catch (error) {
      toast.error(getErrorMessage(error))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="copy-freshness-rules-dialog">
        <DialogHeader>
          <DialogTitle>Copy freshness rules from a team</DialogTitle>
          <DialogDescription>
            Choose a shared team to copy its freshness rules to the
            organization. Project-scoped rules always keep their project target.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="copy-rules-source-team">Source team</Label>
            <select
              id="copy-rules-source-team"
              className="border-input bg-background focus-visible:ring-ring flex h-10 w-full rounded-md border px-3 py-2 text-sm focus-visible:ring-2 focus-visible:outline-none"
              value={sourceTeamId}
              disabled={submitting}
              onChange={event => {
                setSourceTeamId(event.target.value)
              }}
            >
              <option value="">Select a team…</option>
              {teams.map(team => (
                <option key={team.team_id} value={team.team_id}>
                  {team.team_name} ({String(team.item_count)})
                </option>
              ))}
            </select>
          </div>

          <fieldset className="space-y-2" disabled={submitting}>
            <legend className="text-sm font-medium">
              Whole-team rules should apply to
            </legend>
            <div className="flex items-start gap-2 rounded-md border p-2.5">
              <input
                type="radio"
                id="whole-team-target-source"
                name="whole-team-target"
                value="source_team"
                className="mt-1"
                checked={wholeTeamTarget === 'source_team'}
                onChange={() => {
                  setWholeTeamTarget('source_team')
                }}
              />
              <Label
                htmlFor="whole-team-target-source"
                className="cursor-pointer space-y-0.5 font-normal"
              >
                <span className="block text-sm font-medium">
                  This team only
                  {selectedTeam ? ` (${selectedTeam.team_name})` : ''}
                </span>
                <span className="text-muted-foreground block text-xs">
                  Keep the rule scoped to the source team.
                </span>
              </Label>
            </div>
            <div className="flex items-start gap-2 rounded-md border p-2.5">
              <input
                type="radio"
                id="whole-team-target-all"
                name="whole-team-target"
                value="all_teams"
                className="mt-1"
                checked={wholeTeamTarget === 'all_teams'}
                onChange={() => {
                  setWholeTeamTarget('all_teams')
                }}
              />
              <Label
                htmlFor="whole-team-target-all"
                className="cursor-pointer space-y-0.5 font-normal"
              >
                <span className="block text-sm font-medium">All teams</span>
                <span className="text-muted-foreground block text-xs">
                  Apply whole-team rules across every team in the organization.
                </span>
              </Label>
            </div>
          </fieldset>

          {loadingRules && (
            <p className="text-muted-foreground flex items-center gap-2 text-sm">
              <Loader2 className="size-4 animate-spin" />
              Loading team rules…
            </p>
          )}

          {loadError && (
            <Alert variant="destructive">
              <AlertTitle>Could not load team rules</AlertTitle>
              <AlertDescription>{loadError}</AlertDescription>
            </Alert>
          )}

          {rules?.length === 0 && (
            <p className="text-muted-foreground text-sm">
              This team has no freshness rules to copy.
            </p>
          )}

          {rules && rules.length > 0 && (
            <div className="space-y-1.5 rounded-md border p-3 text-sm">
              <p className="font-medium">
                Rules to copy ({String(rules.length)}):
              </p>
              <ul className="max-h-36 list-disc space-y-1 overflow-y-auto pl-5 text-xs">
                {rules.map(rule => (
                  <li key={rule.id}>
                    {describeRule(
                      rule,
                      rule.project_id === null
                        ? undefined
                        : projectNames.get(rule.project_id)
                    )}
                    {describeCopyRuleTarget(rule, wholeTeamTarget)}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button
            variant="outline"
            disabled={submitting}
            onClick={() => {
              onOpenChange(false)
            }}
          >
            Cancel
          </Button>
          <Button
            disabled={!canSubmit}
            onClick={() => {
              void handleCopy()
            }}
          >
            {submitting ? 'Copying…' : 'Copy rules'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

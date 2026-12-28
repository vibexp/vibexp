import { Pencil, Plus, Timer, Trash2 } from 'lucide-react'
import type { ReactNode } from 'react'

import { EmptyState } from '@/components/EmptyState'
import { SettingSourceBadge } from '@/components/settings/SettingSource'
import { StatusBadge } from '@/components/StatusBadge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import type { FreshnessRuleView } from '@/services/freshnessSettingsApi'

import { describeRule, describeRuleTarget } from './freshnessOptions'

interface RulesCardProps {
  rules: FreshnessRuleView[]
  projectNames: Map<string, string>
  teamNames?: Map<string, string>
  showTargetBadge?: boolean
  canEdit: boolean
  canDelete: boolean
  /** Whether only the organization can add a rule. */
  setByOrganization?: boolean
  /** Beside every rule, e.g. whose it is. */
  label?: ReactNode
  onCreate: () => void
  onEdit: (rule: FreshnessRuleView) => void
  onDelete: (rule: FreshnessRuleView) => void
}

const NO_RULES =
  'A rule marks resources stale when nobody has accessed them for a while — for example, artifacts nobody has opened in 90 days. Nothing is flagged until '

function RulesCard({
  rules,
  projectNames,
  teamNames,
  showTargetBadge = false,
  canEdit,
  canDelete,
  setByOrganization = false,
  label,
  onCreate,
  onEdit,
  onDelete,
}: Readonly<RulesCardProps>) {
  if (rules.length === 0) {
    return (
      <EmptyState
        icon={Timer}
        title="No freshness rules"
        description={`${NO_RULES}${setByOrganization ? 'your organization adds one' : 'you add one'}.`}
        actions={
          canEdit ? (
            <Button onClick={onCreate} data-testid="create-rule-button">
              <Plus className="mr-2 size-4" />
              New rule
            </Button>
          ) : undefined
        }
      />
    )
  }

  return (
    <div className="space-y-3">
      {rules.map(rule => (
        <Card key={rule.id} data-testid="freshness-rule-row">
          <CardContent className="flex flex-wrap items-center justify-between gap-3 p-4">
            <div className="space-y-1">
              <p className="text-sm">
                {describeRule(
                  rule,
                  rule.project_id === null
                    ? undefined
                    : (rule.project_name ?? projectNames.get(rule.project_id))
                )}
              </p>
              <div className="flex flex-wrap gap-2">
                {showTargetBadge && (
                  <Badge
                    variant="secondary"
                    data-testid="freshness-rule-target"
                  >
                    {describeRuleTarget(rule, teamNames, projectNames)}
                  </Badge>
                )}
                {!rule.enabled && <Badge variant="outline">Disabled</Badge>}
                {label}
              </div>
            </div>
            {canDelete && (
              <div className="flex gap-1">
                {canEdit && (
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label="Edit rule"
                    onClick={() => {
                      onEdit(rule)
                    }}
                  >
                    <Pencil className="size-4" />
                  </Button>
                )}
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label="Delete rule"
                  onClick={() => {
                    onDelete(rule)
                  }}
                >
                  <Trash2 className="size-4" />
                </Button>
              </div>
            )}
          </CardContent>
        </Card>
      ))}
    </div>
  )
}

/** A team's rules and its organization's are never combined. */
function inheritedRulesNote(
  ownCount: number,
  ownInUse: boolean,
  readOnlyLegacy: boolean
): string {
  if (!ownInUse) return 'Your organization sets the rules for its teams.'
  if (readOnlyLegacy) {
    return ownCount === 0
      ? "Your organization's rules apply to this team."
      : 'Your organization has rules too. They do not apply while this team still has legacy rules of its own.'
  }
  return ownCount === 0
    ? "Your organization's rules apply. As soon as this team has a rule of its own, even a disabled one, none of them do."
    : 'Your organization has rules too. They do not apply while this team has a rule of its own, even a disabled one.'
}

export interface FreshnessRulesSectionProps {
  rules: FreshnessRuleView[]
  organizationRules: FreshnessRuleView[]
  rulesDescription: string
  rulesInUse: boolean
  canEdit: boolean
  canChangeRules: boolean
  readOnlyLegacy: boolean
  ownSource: 'team' | 'organization'
  projectNames: Map<string, string>
  teamNames?: Map<string, string>
  rulesHeaderAction?: ReactNode
  onCreate: () => void
  onEdit: (rule: FreshnessRuleView) => void
  onDelete: (rule: FreshnessRuleView) => void
}

export function FreshnessRulesSection({
  rules,
  organizationRules,
  rulesDescription,
  rulesInUse,
  canEdit,
  canChangeRules,
  readOnlyLegacy,
  ownSource,
  projectNames,
  teamNames,
  rulesHeaderAction,
  onCreate,
  onEdit,
  onDelete,
}: Readonly<FreshnessRulesSectionProps>) {
  const inheritsRules =
    organizationRules.length > 0 && (rules.length === 0 || !rulesInUse)

  let ownLabel: ReactNode
  if (!rulesInUse) {
    ownLabel = <StatusBadge tone="warning">Not in use</StatusBadge>
  } else if (readOnlyLegacy) {
    ownLabel = <StatusBadge tone="warning">Legacy</StatusBadge>
  }

  return (
    <section className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-lg font-semibold">Rules</h2>
          <p className="text-muted-foreground text-sm">{rulesDescription}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          {rulesHeaderAction}
          {canChangeRules && rules.length + organizationRules.length > 0 && (
            <Button onClick={onCreate} data-testid="create-rule-button">
              <Plus className="mr-2 size-4" />
              New rule
            </Button>
          )}
        </div>
      </div>

      {(organizationRules.length > 0 || !rulesInUse) && (
        <p className="text-muted-foreground text-sm">
          {inheritedRulesNote(rules.length, rulesInUse, readOnlyLegacy)}
        </p>
      )}

      {inheritsRules && (
        <RulesCard
          rules={organizationRules}
          projectNames={projectNames}
          canEdit={false}
          canDelete={false}
          label={
            <SettingSourceBadge source="organization" ownSource={ownSource} />
          }
          onCreate={onCreate}
          onEdit={onEdit}
          onDelete={onDelete}
        />
      )}

      {(rules.length > 0 || !inheritsRules) && (
        <RulesCard
          rules={rules}
          projectNames={projectNames}
          teamNames={teamNames}
          showTargetBadge={ownSource === 'organization'}
          canEdit={canChangeRules}
          canDelete={canEdit}
          setByOrganization={readOnlyLegacy || !rulesInUse}
          label={ownLabel}
          onCreate={onCreate}
          onEdit={onEdit}
          onDelete={onDelete}
        />
      )}
    </section>
  )
}

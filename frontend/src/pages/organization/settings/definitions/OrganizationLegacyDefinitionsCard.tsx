import { ArrowUpRight } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import { StatusBadge } from '@/components/StatusBadge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  type CurrentUserOrganization,
  useOrganizationPermissions,
} from '@/hooks/useOrganizationPermissions'
import {
  organizationDefinitionsAndFreshnessService,
  type OrganizationLegacyDefinitionsGroupUsage,
} from '@/services/organizationDefinitionsAndFreshnessService'

import {
  type LegacyDefinitionCandidate,
  type LegacyDefinitionKind,
  PromoteDefinitionDialog,
} from './PromoteDefinitionDialog'

interface GroupedLegacyDefinition {
  key: string
  resourceType: string
  slug: string
  names: string[]
  teamNames: string[]
  totalResources: number
}

function groupLegacyDefinitions(
  usage: OrganizationLegacyDefinitionsGroupUsage
): GroupedLegacyDefinition[] {
  const byKey = new Map<string, GroupedLegacyDefinition>()
  for (const team of usage.teams) {
    for (const def of team.definitions) {
      const key = `${def.resource_type}:${def.slug}`
      const existing = byKey.get(key)
      if (existing) {
        if (!existing.names.includes(def.name)) existing.names.push(def.name)
        if (!existing.teamNames.includes(team.team_name)) {
          existing.teamNames.push(team.team_name)
        }
        existing.totalResources += def.resource_count
      } else {
        byKey.set(key, {
          key,
          resourceType: def.resource_type,
          slug: def.slug,
          names: [def.name],
          teamNames: [team.team_name],
          totalResources: def.resource_count,
        })
      }
    }
  }
  return Array.from(byKey.values())
}

interface OrganizationLegacyDefinitionsCardProps {
  organization: CurrentUserOrganization
  kind: LegacyDefinitionKind
  onPromoted: () => void
  refreshKey?: number
}

/**
 * Lists legacy team statuses or artifact types with their usage and lets an
 * organization admin promote them to the organization (#2002).
 *
 * Disappears completely when empty.
 */
export function OrganizationLegacyDefinitionsCard({
  organization,
  kind,
  onPromoted,
  refreshKey = 0,
}: Readonly<OrganizationLegacyDefinitionsCardProps>) {
  const { can } = useOrganizationPermissions(organization)
  const canManage = can('org.settings.update')
  const [groupUsage, setGroupUsage] =
    useState<OrganizationLegacyDefinitionsGroupUsage | null>(null)
  const [promoting, setPromoting] = useState<LegacyDefinitionCandidate | null>(
    null
  )

  const load = useCallback(async () => {
    if (!canManage) return
    try {
      const usage =
        await organizationDefinitionsAndFreshnessService.getTeamUsage(
          organization.id
        )
      setGroupUsage(kind === 'status' ? usage.statuses : usage.artifact_types)
    } catch {
      // Non-blocking: organization definition CRUD stays usable.
    }
  }, [canManage, organization.id, kind])

  useEffect(() => {
    void load()
  }, [load, refreshKey])

  if (!canManage || !groupUsage) {
    return null
  }

  const grouped = groupLegacyDefinitions(groupUsage)
  if (grouped.length === 0) {
    return null
  }

  const plural = kind === 'status' ? 'statuses' : 'artifact types'

  const handlePromoted = async () => {
    await load()
    onPromoted()
  }

  return (
    <>
      <Card data-testid={`legacy-team-${kind}-list`}>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle>Legacy team {plural}</CardTitle>
            <StatusBadge tone="warning">
              {String(grouped.length)} to review
            </StatusBadge>
          </div>
          <CardDescription>
            Shared teams still define these custom {plural}. Promote any you
            want to keep at the organization level; existing resources keep
            working without changes.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <ul className="divide-y">
            {grouped.map(item => (
              <li
                key={item.key}
                className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
              >
                <div className="space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-medium">
                      {item.names.join(' / ')}
                    </span>
                    <code className="bg-muted rounded px-1.5 py-0.5 text-xs">
                      {item.slug}
                    </code>
                    {kind === 'status' && (
                      <StatusBadge tone="neutral">
                        {item.resourceType}
                      </StatusBadge>
                    )}
                    {item.names.length > 1 && (
                      <StatusBadge tone="warning">Names differ</StatusBadge>
                    )}
                  </div>
                  <p className="text-muted-foreground text-xs">
                    Teams: {item.teamNames.join(', ')} ·{' '}
                    {String(item.totalResources)} resource(s)
                  </p>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setPromoting({
                      resourceType: item.resourceType,
                      slug: item.slug,
                    })
                  }}
                >
                  <ArrowUpRight className="mr-1.5 size-4" />
                  Promote to organization
                </Button>
              </li>
            ))}
          </ul>
        </CardContent>
      </Card>

      <PromoteDefinitionDialog
        open={promoting !== null}
        onOpenChange={open => {
          if (!open) setPromoting(null)
        }}
        organizationId={organization.id}
        kind={kind}
        candidate={promoting}
        onPromoted={handlePromoted}
      />
    </>
  )
}

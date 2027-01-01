import { Eye } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { useOptionalTeam } from '@/contexts/useOptionalTeam'
import { isSharedTeamAccess } from '@/hooks/usePermissions'

interface SharedTeamReadOnlyStateProps {
  /** Human-readable name of the member-only section (e.g., "AI Feeds"). */
  section: string
  /** Name of the shared team being viewed, when known. */
  teamName?: string
  /** Optional browse destination; defaults to Prompts. */
  backTo?: string
  backLabel?: string
}

/**
 * Clear read-only empty state rendered when a share reader visits a
 * member-only or write-only URL directly (#1714).
 */
export function SharedTeamReadOnlyState({
  section,
  teamName,
  backTo = '/prompts',
  backLabel = 'Browse prompts',
}: Readonly<SharedTeamReadOnlyStateProps>) {
  const teamClause = teamName ? `"${teamName}"` : 'this team'
  return (
    <Card className="mx-auto max-w-lg" data-testid="shared-team-readonly-guard">
      <CardContent className="space-y-4 p-6">
        <div className="flex items-start gap-3">
          <div className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-md">
            <Eye className="size-4" aria-hidden />
          </div>
          <div className="space-y-1">
            <h1 className="text-base font-semibold">
              {section} is not available in a shared team
            </h1>
            <p className="text-muted-foreground text-sm">
              You have read-only access to {teamClause} through an organization
              team share. Only members of {teamClause} can access{' '}
              {section.toLowerCase()}.
            </p>
          </div>
        </div>
        <div>
          <Button asChild variant="outline" size="sm">
            <Link to={backTo}>{backLabel}</Link>
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}

/**
 * Route guard for top-level member-only and write-only pages (#1714): while
 * viewing a shared team, direct URL visits render `SharedTeamReadOnlyState`
 * instead of mounting a page whose API calls would answer 403.
 */
export function RequireMemberTeam({
  section,
  children,
}: Readonly<{ section: string; children: ReactNode }>) {
  const teamCtx = useOptionalTeam()
  if (teamCtx?.isLoading) return null
  if (isSharedTeamAccess(teamCtx?.currentTeam)) {
    return (
      <SharedTeamReadOnlyState
        section={section}
        teamName={teamCtx?.currentTeam?.name}
      />
    )
  }
  return <>{children}</>
}

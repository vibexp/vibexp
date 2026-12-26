import { useLocation } from 'react-router'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useOrganization } from '@/contexts/OrganizationContext'
import { TeamUnavailable } from '@/pages/teams/TeamUnavailable'

/**
 * Shown for the address of a team in another organization of the user: names the
 * organization, nothing of the team, and offers to switch.
 */
export function OtherOrganizationTeam({
  organizationId,
}: Readonly<{ organizationId: string }>) {
  const { organizations, switchOrganization } = useOrganization()
  const { pathname, search, hash } = useLocation()
  const organization = organizations.find(
    o => o.id === organizationId && o.status === 'active'
  )
  if (!organization) return <TeamUnavailable />

  return (
    <Alert>
      <AlertTitle>This team belongs to {organization.name}</AlertTitle>
      <AlertDescription className="space-y-3">
        <p>Switch to that organization to open it.</p>
        <Button
          size="sm"
          className="max-w-full"
          onClick={() => {
            switchOrganization(organization.id, `${pathname}${search}${hash}`)
          }}
        >
          <span className="truncate">Switch to {organization.name}</span>
        </Button>
      </AlertDescription>
    </Alert>
  )
}

import { Building2, LogOut, Shield } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { STORAGE_KEYS } from '@/constants/storageKeys'
import { useAuth } from '@/contexts/useAuth'
import { PublicPageBrand } from '@/features/site-info/PublicPageBrand'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import { PendingInvitationCard } from '@/pages/teams/PendingInvitationCard'
import type { PendingTeamInvitation } from '@/services/teamService'
import { teamService } from '@/services/teamService'
import { mapInvitationError } from '@/utils/invitationErrors'
import { hardRedirect } from '@/utils/navigation'
import { sessionStore } from '@/utils/storage'

/**
 * The page a signed-in user with no organization sees instead of the
 * workspace (#1748). It lists their pending invitations, since accepting one
 * is the way back in, and offers sign-out, plus the admin portal to an
 * instance admin (who needs no organization to run the instance).
 *
 * Accepting loads the workspace afresh: `/auth/me` then lists the
 * organization, and `RequireOrganization` renders the workspace.
 */
export function NoOrganizationPage() {
  const { user, logout } = useAuth()
  const { handleError } = useErrorHandler()
  const [invitations, setInvitations] = useState<PendingTeamInvitation[]>([])
  const [isLoading, setIsLoading] = useState(true)

  const load = useCallback(async () => {
    setIsLoading(true)
    try {
      setInvitations(await teamService.getPendingInvitations())
    } catch (error) {
      handleError(error, 'Failed to load your invitations')
      setInvitations([])
    } finally {
      setIsLoading(false)
    }
  }, [handleError])

  useEffect(() => {
    void load()
  }, [load])

  const accept = async (invitation: PendingTeamInvitation) => {
    let joined: { team_id: string; team_name: string }
    try {
      joined = await teamService.acceptInvitation(invitation.token)
    } catch (error) {
      const view = mapInvitationError(error)
      toast.error(view.title, { description: view.description })
      return
    }
    // A full load, not an in-app navigation: it reads /auth/me afresh and
    // RequireOrganization confirms the membership again, so a refresh that
    // fails cannot leave the user on this page. The joined team goes through
    // the same handoff AcceptInvitation uses: InvitationAcceptHandshake
    // selects it and welcomes the user after the load. An organization
    // invitation that assigns no team just lands on the workspace.
    if (joined.team_id) {
      sessionStore.set(STORAGE_KEYS.INVITATION_JUST_ACCEPTED, {
        team_id: joined.team_id,
        team_name: joined.team_name,
      })
      hardRedirect(`/teams/${joined.team_id}`)
      return
    }
    hardRedirect('/')
  }

  const decline = async (invitation: PendingTeamInvitation) => {
    try {
      await teamService.rejectInvitation(invitation.token)
    } catch (error) {
      handleError(error, 'Failed to decline the invitation')
      return
    }
    toast.info(`Invitation to ${invitation.team_name} declined.`)
    setInvitations(prev => prev.filter(inv => inv.id !== invitation.id))
  }

  return (
    <div className="bg-background flex min-h-screen items-start justify-center px-4 py-12 sm:py-20">
      <div className="w-full max-w-xl space-y-6">
        <PublicPageBrand />
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Building2 className="size-5" />
              You are not a member of any organization
            </CardTitle>
            <CardDescription>
              {user?.email ? `You are signed in as ${user.email}. ` : ''}
              To get back in, accept an invitation below or ask an organization
              admin to invite you. An account without an organization is deleted
              30 days after it lost its last membership; the content it wrote in
              teams stays.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            {user?.is_instance_admin && (
              <Button asChild size="sm" variant="outline">
                <Link to="/admin">
                  <Shield className="mr-2 size-4" />
                  Admin portal
                </Link>
              </Button>
            )}
            <Button size="sm" variant="outline" onClick={logout}>
              <LogOut className="mr-2 size-4" />
              Sign out
            </Button>
          </CardContent>
        </Card>

        <section aria-labelledby="no-org-invitations" className="space-y-3">
          <h2 id="no-org-invitations" className="text-base font-semibold">
            Pending invitations
          </h2>
          {isLoading && <Skeleton className="h-32 w-full" />}
          {!isLoading && invitations.length === 0 && (
            <p className="text-muted-foreground text-sm">
              You have no pending invitations.
            </p>
          )}
          {!isLoading &&
            invitations.map(invitation => (
              <PendingInvitationCard
                key={invitation.id}
                invitation={invitation}
                onAccept={accept}
                onReject={decline}
              />
            ))}
        </section>
      </div>
    </div>
  )
}

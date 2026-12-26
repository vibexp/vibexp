import { AlertCircle, Check, Loader2, UserPlus, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router'

import { InvitationTeams } from '@/components/invitations/InvitationTeams'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import { STORAGE_KEYS } from '@/constants/storageKeys'
import { useAuth } from '@/contexts/useAuth'
import { PublicCardPage } from '@/features/site-info/PublicPageBrand'
import { useSiteInfo } from '@/features/site-info/useSiteInfo'
import { useEnterJoinedOrganization } from '@/hooks/useEnterJoinedOrganization'
import type { TeamInvitation } from '@/services/teamService'
import { teamService } from '@/services/teamService'
import {
  type InvitationDisplay,
  invitationDisplay,
  welcomeName,
} from '@/utils/invitationDisplay'
import {
  GENERIC_ACCEPT_ERROR,
  INVALID_LINK_ERROR,
  type InvitationErrorView,
  mapInvitationError,
} from '@/utils/invitationErrors'
import { sessionStore } from '@/utils/storage'

import { SignedOutInvitation } from './invitation/SignedOutInvitation'

export function AcceptInvitation() {
  const { token } = useParams<{ token: string }>()
  const {
    isAuthenticated,
    isLoading: authLoading,
    checkPendingInvitation,
  } = useAuth()
  const navigate = useNavigate()
  const enterOrganization = useEnterJoinedOrganization()

  const [invitation, setInvitation] = useState<TeamInvitation | null>(null)
  // The token this page resolved (route param, or the one stashed before sign-in).
  // Accept/reject use THIS rather than re-reading it off the response body, so the
  // flow never depends on the API echoing the credential back to us.
  const [resolvedToken, setResolvedToken] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [errorView, setErrorView] = useState<InvitationErrorView | null>(null)
  const [processing, setProcessing] = useState(false)
  // A signed-out visitor sees the invitation through its public preview
  // (#1440) instead of being sent to sign in first.
  const [signedOutToken, setSignedOutToken] = useState<string | null>(null)
  const { displayName } = useSiteInfo()

  useEffect(() => {
    const fetchInvitation = async () => {
      if (authLoading) return

      // Signed out: show the invitation through its public preview (#1440).
      // The stashed token is only READ here, never consumed: the signed-out
      // view stashes it on purpose before a sign-in round trip, and this
      // effect runs again when that sign-in starts.
      if (!isAuthenticated) {
        const signedOut =
          token ?? sessionStore.get(STORAGE_KEYS.PENDING_INVITATION_TOKEN)
        if (signedOut) {
          setSignedOutToken(signedOut)
        } else {
          setErrorView(INVALID_LINK_ERROR)
        }
        setLoading(false)
        return
      }

      const pendingToken = checkPendingInvitation()
      const invitationToken = token ?? pendingToken

      if (!invitationToken) {
        setErrorView(INVALID_LINK_ERROR)
        setLoading(false)
        return
      }

      try {
        setLoading(true)
        const response = await teamService.getInvitationByToken(invitationToken)
        setInvitation(response.invitation)
        setResolvedToken(invitationToken)
      } catch (err) {
        console.error('Failed to fetch invitation:', err)
        setErrorView(mapInvitationError(err))
      } finally {
        setLoading(false)
      }
    }

    void fetchInvitation()
  }, [token, isAuthenticated, authLoading, navigate, checkPendingInvitation])

  const handleAccept = async () => {
    if (!invitation || !resolvedToken) return
    try {
      setProcessing(true)
      const response = await teamService.acceptInvitation(resolvedToken)
      sessionStore.remove(STORAGE_KEYS.PENDING_INVITATION_TOKEN)
      if (await enterOrganization(response)) return
      // Hand off to the in-app handshake (mounted inside TeamProvider)
      // which will switch the active team and show the welcome toast.
      sessionStore.set(STORAGE_KEYS.INVITATION_JUST_ACCEPTED, {
        team_id: response.team_id,
        team_name: response.team_name,
        welcome_name: welcomeName(response),
      })
      void navigate(`/teams/${response.team_id}`)
    } catch (err) {
      console.error('Failed to accept invitation:', err)
      const view = mapInvitationError(err)
      // For "ok-load, fail-accept" cases keep the previous wording for
      // generic 5xx so existing tests / muscle memory don't shift.
      setErrorView(
        view.title === "Couldn't load invitation" ? GENERIC_ACCEPT_ERROR : view
      )
    } finally {
      setProcessing(false)
    }
  }

  const handleReject = async () => {
    if (!invitation || !resolvedToken) return
    try {
      setProcessing(true)
      await teamService.rejectInvitation(resolvedToken)
      sessionStore.remove(STORAGE_KEYS.PENDING_INVITATION_TOKEN)
      void navigate('/', { state: { message: 'Invitation rejected' } })
    } catch (err) {
      console.error('Failed to reject invitation:', err)
      setErrorView({
        title: "Couldn't reject invitation",
        description: 'Failed to reject invitation. Please try again.',
      })
    } finally {
      setProcessing(false)
    }
  }

  // Not gated on the auth loading flag: starting a provider sign-in sets it,
  // and the view must stay mounted to show a failure to start.
  if (signedOutToken && !isAuthenticated) {
    return <SignedOutInvitation token={signedOutToken} />
  }

  if (loading || authLoading) {
    return (
      <PublicCardPage>
        <div className="flex flex-col items-center gap-3 text-center">
          <Loader2 className="text-primary size-10 animate-spin" />
          <p className="text-muted-foreground text-sm">Loading invitation…</p>
        </div>
      </PublicCardPage>
    )
  }

  if (errorView) {
    return (
      <PublicCardPage>
        <Card className="w-full max-w-md">
          <CardContent className="flex flex-col gap-4 p-6">
            <Alert variant="destructive">
              <AlertCircle className="size-4" />
              <AlertTitle>{errorView.title}</AlertTitle>
              <AlertDescription>{errorView.description}</AlertDescription>
            </Alert>
            <Button
              onClick={() => {
                void navigate('/')
              }}
            >
              Go to dashboard
            </Button>
          </CardContent>
        </Card>
      </PublicCardPage>
    )
  }

  if (!invitation) {
    return null
  }

  const display = invitationDisplay(invitation)
  const isOrganization = display.kind === 'organization'

  return (
    <PublicCardPage>
      <Card className="w-full max-w-lg">
        <CardHeader className="text-center">
          <div className="bg-primary text-primary-foreground mx-auto mb-2 flex size-12 items-center justify-center rounded-full">
            <UserPlus className="size-6" />
          </div>
          <CardTitle>{display.title}</CardTitle>
          <CardDescription>
            You&apos;ve been invited to join {display.noun} on {displayName}.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="bg-muted/40 space-y-3 rounded-lg border p-4">
            <InfoRow label={isOrganization ? 'Organization' : 'Team'}>
              <span className="font-medium">{display.name}</span>
            </InfoRow>
            {isOrganization && (
              <>
                <Separator />
                <InfoRow label="Role">{display.roleLabel}</InfoRow>
                <Separator />
                <InfoRow label="Teams">
                  <InvitationTeams teams={display.teams} />
                </InfoRow>
              </>
            )}
            {invitation.invited_by && (
              <>
                <Separator />
                <InfoRow label="Invited by">
                  <div>
                    <div className="font-medium">
                      {invitation.invited_by.name}
                    </div>
                    <div className="text-muted-foreground text-xs">
                      {invitation.invited_by.email}
                    </div>
                  </div>
                </InfoRow>
              </>
            )}
            <Separator />
            <InfoRow label="Invited email">{invitation.invitee_email}</InfoRow>
            <Separator />
            <InfoRow label="Expires">
              {new Date(invitation.expires_at).toLocaleString('en-US', {
                year: 'numeric',
                month: 'long',
                day: 'numeric',
                hour: '2-digit',
                minute: '2-digit',
              })}
            </InfoRow>
          </div>

          <div className="flex gap-2">
            <Button
              className="flex-1"
              disabled={processing}
              onClick={() => {
                void handleAccept()
              }}
            >
              <Check className="mr-2 size-4" />
              {processing ? 'Working…' : 'Accept invitation'}
            </Button>
            <Button
              variant="outline"
              className="flex-1"
              disabled={processing}
              onClick={() => {
                void handleReject()
              }}
            >
              <X className="mr-2 size-4" />
              {processing ? 'Working…' : 'Reject'}
            </Button>
          </div>

          <p className="text-muted-foreground text-center text-xs">
            {acceptNote(display)}
          </p>
        </CardContent>
      </Card>
    </PublicCardPage>
  )
}

function acceptNote(display: InvitationDisplay): string {
  if (display.kind === 'team') {
    return "By accepting, you'll be added to the team and gain access to shared resources."
  }
  return display.teams.length > 0
    ? "By accepting, you'll join the organization and the teams listed above."
    : "By accepting, you'll join the organization."
}

function InfoRow({
  label,
  children,
}: Readonly<{
  label: string
  children: React.ReactNode
}>) {
  return (
    <div className="flex items-start justify-between gap-4 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <div className="text-right">{children}</div>
    </div>
  )
}

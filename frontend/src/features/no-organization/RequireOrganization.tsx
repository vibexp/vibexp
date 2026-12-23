import type { ReactNode } from 'react'
import { useCallback, useEffect, useState } from 'react'

import { Button } from '@/components/ui/button'
import { useAuth } from '@/contexts/useAuth'

import { NoOrganizationPage } from './NoOrganizationPage'
import { listMyOrganizations } from './organizations'

type Check = 'checking' | 'none' | 'member' | 'error'

function CenteredStatus({ children }: Readonly<{ children: ReactNode }>) {
  return (
    <div className="flex min-h-[50vh] flex-col items-center justify-center gap-3 p-6 text-center">
      {children}
    </div>
  )
}

/**
 * Renders its children (the team workspace) only for a user who belongs to an
 * organization. A user with none, typically someone removed from their only
 * organization (#1748), gets the holding page instead, and no team request is
 * made, because `TeamProvider` sits inside this gate.
 *
 * `/auth/me` reports `organizations: []` both for a user with none and when its
 * own lookup fails (#1736), so an empty list is confirmed with
 * `GET /api/v1/organizations`, which propagates errors, before the holding page
 * is shown. A failed confirmation shows an error with a retry, never the
 * holding page; a non-empty one lets the user through.
 */
export function RequireOrganization({
  children,
}: Readonly<{ children: ReactNode }>) {
  const { user } = useAuth()
  const hasOrganization = (user?.organizations.length ?? 0) > 0
  const userId = user?.id
  const [check, setCheck] = useState<Check>('checking')

  const confirm = useCallback(async () => {
    setCheck('checking')
    try {
      const organizations = await listMyOrganizations()
      setCheck(organizations.length > 0 ? 'member' : 'none')
    } catch (error) {
      console.error('Failed to list the organizations of the user:', error)
      setCheck('error')
    }
  }, [])

  useEffect(() => {
    if (!userId || hasOrganization) return
    void confirm()
  }, [userId, hasOrganization, confirm])

  if (!user || hasOrganization || check === 'member') {
    return <>{children}</>
  }
  if (check === 'none') {
    return <NoOrganizationPage />
  }
  if (check === 'error') {
    return (
      <CenteredStatus>
        <p className="text-sm font-medium">
          We could not load your organizations.
        </p>
        <Button
          size="sm"
          variant="outline"
          onClick={() => {
            void confirm()
          }}
        >
          Try again
        </Button>
      </CenteredStatus>
    )
  }
  return (
    <CenteredStatus>
      <p className="text-muted-foreground text-sm">Loading…</p>
    </CenteredStatus>
  )
}

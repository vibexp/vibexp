import { useEffect, useRef } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { consumeReturnTo } from '@/utils/returnTo'

/**
 * Resume a `return_to` destination after the user has signed in.
 *
 * Mounted inside `MainApp` (i.e. only after the AuthGate passes). The backend
 * redirects a completed provider login to the app root ("/"), so a path stashed
 * before login (e.g. by the OAuth consent page that bounced a signed-out visitor
 * to `/login?return_to=...`) is read-and-cleared here and navigated to. Absent
 * (or unsafe) `return_to` defaults to "/", in which case there is nothing to do.
 *
 * Renders nothing.
 */
export function ReturnToResumeAfterAuth() {
  const navigate = useNavigate()
  const location = useLocation()
  const ranRef = useRef(false)

  useEffect(() => {
    if (ranRef.current) return
    ranRef.current = true

    const returnTo = consumeReturnTo()
    // Nothing stashed (defaulted to "/"), or a leftover: a completed login
    // always lands on "/", so anywhere else the user opened the page themselves
    // and the address belongs to a login they abandoned.
    if (returnTo === '/' || location.pathname !== '/') return

    void navigate(returnTo, { replace: true })
  }, [navigate, location.pathname])

  return null
}

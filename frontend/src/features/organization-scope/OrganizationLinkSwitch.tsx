import { type ReactNode, useEffect } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useOrganization } from '@/contexts/OrganizationContext'

export const ORGANIZATION_QUERY_PARAM = 'organization'

function stripOrganizationParam(
  pathname: string,
  search: string,
  hash: string
): string {
  const params = new URLSearchParams(search)
  params.delete(ORGANIZATION_QUERY_PARAM)
  const remaining = params.toString()
  const query = remaining ? `?${remaining}` : ''
  return `${pathname}${query}${hash}`
}

/**
 * Handles notification and deep links carrying `?organization=<id>`.
 *
 * Mounted above `OrganizationScope`: if the link names another organization the
 * user belongs to, switches to it before mounting the workspace so nothing
 * renders or fetches under the previous organization. Strips the query
 * parameter once handled.
 */
export function OrganizationLinkSwitch({
  children,
}: Readonly<{ children: ReactNode }>) {
  const { currentOrganization, organizations, switchOrganization } =
    useOrganization()
  const { pathname, search, hash } = useLocation()
  const navigate = useNavigate()

  const requestedOrgId = new URLSearchParams(search)
    .get(ORGANIZATION_QUERY_PARAM)
    ?.trim()
  const targetOrg = requestedOrgId
    ? organizations.find(o => o.id === requestedOrgId)
    : undefined
  const needsSwitch = Boolean(
    targetOrg && targetOrg.id !== currentOrganization?.id
  )

  useEffect(() => {
    if (!requestedOrgId) return

    const targetPath = stripOrganizationParam(pathname, search, hash)
    if (targetOrg && targetOrg.id !== currentOrganization?.id) {
      switchOrganization(targetOrg.id, targetPath, { replace: true })
      return
    }
    void navigate(targetPath, { replace: true })
  }, [
    requestedOrgId,
    targetOrg,
    currentOrganization?.id,
    pathname,
    search,
    hash,
    switchOrganization,
    navigate,
  ])

  if (needsSwitch) {
    return null
  }

  return <>{children}</>
}

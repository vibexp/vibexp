import { useEffect, useState } from 'react'

import type { OrganizationInvitation } from '@/services/organizationInvitationService'
import { organizationInvitationService } from '@/services/organizationInvitationService'
import { getErrorMessage } from '@/utils/errorHandling'

export const INVITATIONS_PAGE_SIZE = 20

interface InvitationListState {
  invitations: OrganizationInvitation[]
  loading: boolean
  error: string | null
  total: number
  totalPages: number
}

const INITIAL: InvitationListState = {
  invitations: [],
  loading: true,
  error: null,
  total: 0,
  totalPages: 0,
}

/** One page of the organization's pending (and expired) invitations. */
export function useOrganizationInvitations(
  organizationId: string,
  page: number,
  reloadKey: number
): InvitationListState {
  const [state, setState] = useState<InvitationListState>(INITIAL)

  useEffect(() => {
    let cancelled = false
    setState(prev => ({ ...prev, loading: true, error: null }))
    organizationInvitationService
      .list(organizationId, page, INVITATIONS_PAGE_SIZE)
      .then(response => {
        if (cancelled) return
        setState({
          invitations: response.invitations,
          loading: false,
          error: null,
          total: response.total_count,
          totalPages: response.total_pages,
        })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setState(prev => ({
          ...prev,
          loading: false,
          error: getErrorMessage(error, 'Failed to load the invitations'),
        }))
      })
    return () => {
      cancelled = true
    }
  }, [organizationId, page, reloadKey])

  return state
}

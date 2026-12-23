import { useCallback, useEffect, useState } from 'react'

import { getErrorMessage } from '@/utils/errorHandling'

import type {
  OrganizationMember,
  OrganizationMemberRow,
  OrganizationMemberStatus,
} from './organizationMembersService'
import {
  organizationMembersService,
  toMemberRow,
} from './organizationMembersService'

export const PAGE_SIZE = 20

interface ListState {
  members: OrganizationMemberRow[]
  loading: boolean
  error: string | null
  total: number
  totalPages: number
}

const INITIAL: ListState = {
  members: [],
  loading: true,
  error: null,
  total: 0,
  totalPages: 0,
}

export interface OrganizationMemberListQuery {
  organizationId: string
  status: OrganizationMemberStatus
  page: number
  search: string
  /** Bumped by the page after a write, to refetch. */
  reloadKey: number
}

export interface UseOrganizationMemberListResult extends ListState {
  /** Replaces one row in place (an optimistic role change, or its revert). */
  replaceMember: (member: OrganizationMember) => void
}

/** One page of the organization's member list, server-side searched. */
export function useOrganizationMemberList({
  organizationId,
  status,
  page,
  search,
  reloadKey,
}: OrganizationMemberListQuery): UseOrganizationMemberListResult {
  const [state, setState] = useState<ListState>(INITIAL)

  useEffect(() => {
    let cancelled = false
    setState(prev => ({ ...prev, loading: true, error: null }))
    organizationMembersService
      .listMembers(organizationId, { status, page, limit: PAGE_SIZE, search })
      .then(response => {
        if (cancelled) return
        setState({
          members: response.members.map(toMemberRow),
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
          error: getErrorMessage(error, 'Failed to load the members'),
        }))
      })
    return () => {
      cancelled = true
    }
  }, [organizationId, status, page, search, reloadKey])

  const replaceMember = useCallback((member: OrganizationMember) => {
    setState(prev => ({
      ...prev,
      members: prev.members.map(m =>
        m.user_id === member.user_id ? toMemberRow(member) : m
      ),
    }))
  }, [])

  return { ...state, replaceMember }
}

import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  type AdminOrganization,
  adminOrganizationService,
} from '@/services/adminOrganizationService'

import { MoveTeamDialog } from '../MoveTeamDialog'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/services/adminOrganizationService', () => ({
  adminOrganizationService: {
    listOrganizations: vi.fn(),
    moveTeam: vi.fn(),
  },
}))

const mockService = vi.mocked(adminOrganizationService)

function makeOrg(id: string, status = 'active'): AdminOrganization {
  return {
    id,
    name: `Org ${id}`,
    slug: id,
    status,
    purge_after: null,
    is_default: false,
    owners: [],
    pending_owner_invitations: [],
    usage: {
      members: 0,
      teams: 0,
      projects: 0,
      resources: 0,
      attachment_bytes: 0,
    },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  } as AdminOrganization
}

const LOADING = 'Loading organizations…'
const TOO_FEW = 'At least two active organizations required'
const FORM_LABEL = 'Source organization'

beforeEach(() => {
  vi.clearAllMocks()
})

// Pins each of the dialog's three bodies (#2022).
describe('MoveTeamDialog body', () => {
  it('shows only the loading line while all pages load', () => {
    mockService.listOrganizations.mockReturnValue(new Promise(() => {}))
    render(
      <MoveTeamDialog
        open
        onOpenChange={vi.fn()}
        organizations={[makeOrg('a')]}
        totalPages={2}
        onMoved={vi.fn()}
      />
    )
    expect(screen.getByText(LOADING)).toBeInTheDocument()
    expect(screen.queryByText(TOO_FEW)).not.toBeInTheDocument()
    expect(screen.queryByLabelText(FORM_LABEL)).not.toBeInTheDocument()
  })

  it('asks for a second active organization when fewer than two are active', () => {
    render(
      <MoveTeamDialog
        open
        onOpenChange={vi.fn()}
        organizations={[makeOrg('a'), makeOrg('b', 'suspended')]}
        onMoved={vi.fn()}
      />
    )
    expect(screen.getByText(TOO_FEW)).toBeInTheDocument()
    expect(
      screen.getByText(
        'Create or reactivate another organization before moving a team.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(LOADING)).not.toBeInTheDocument()
    expect(screen.queryByLabelText(FORM_LABEL)).not.toBeInTheDocument()
  })

  it('shows the form once two organizations are active', () => {
    render(
      <MoveTeamDialog
        open
        onOpenChange={vi.fn()}
        organizations={[makeOrg('a'), makeOrg('b')]}
        onMoved={vi.fn()}
      />
    )
    expect(screen.getByLabelText(FORM_LABEL)).toBeInTheDocument()
    expect(screen.queryByText(LOADING)).not.toBeInTheDocument()
    expect(screen.queryByText(TOO_FEW)).not.toBeInTheDocument()
  })
})

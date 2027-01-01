import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ShellProvider } from '@/components/layout/ShellContext'
import { ResourceReadingPage } from '@/components/resource-detail/ResourceReadingPage'
import { mockViewportWidth } from '@/lib/testing/matchMedia'
import type { Team } from '@/services/teamService'

const mockTeamCtx = vi.hoisted(() => ({
  currentTeam: null as Team | null,
}))
const mockListAttachments = vi.hoisted(() => vi.fn())
const mockListComments = vi.hoisted(() => vi.fn())

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({
    currentTeam: mockTeamCtx.currentTeam,
    teams: mockTeamCtx.currentTeam ? [mockTeamCtx.currentTeam] : [],
    isLoading: false,
    setCurrentTeam: vi.fn(),
    refreshTeams: vi.fn(),
  }),
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))
vi.mock('@/hooks', () => ({
  useAlerts: () => ({ showSuccess: vi.fn(), showError: vi.fn() }),
}))
vi.mock('@/services/attachmentService', () => ({
  attachmentService: {
    list: (...args: unknown[]) => mockListAttachments(...args),
    upload: vi.fn(),
    remove: vi.fn(),
    download: vi.fn(),
  },
}))
vi.mock('@/components/comments/CommentsPanel', () => ({
  CommentsPanel: () => {
    mockListComments()
    return <div data-testid="comments-panel" />
  },
}))
vi.mock('@/components/relations/RelationsPanel', () => ({
  RelationsPanel: () => <div data-testid="relations-panel" />,
}))
vi.mock('@/components/access-activity/AccessActivityPanel', () => ({
  AccessActivityPanel: () => <div data-testid="activity-panel" />,
}))

const SHARED_TEAM: Team = {
  id: 'team-shared',
  organization_id: 'org-1',
  owner_id: 'owner-1',
  name: 'Org Brain',
  slug: 'org-brain',
  description: '',
  is_personal: false,
  role: '',
  access: 'shared',
  permissions: [],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

beforeEach(() => {
  vi.clearAllMocks()
  mockTeamCtx.currentTeam = SHARED_TEAM
  mockListAttachments.mockResolvedValue({
    attachments: [
      {
        id: 'att-1',
        team_id: SHARED_TEAM.id,
        owner_type: 'artifact',
        owner_id: 'art-1',
        file_name: 'handbook.pdf',
        content_type: 'application/pdf',
        size_bytes: 1024,
        created_at: '2026-01-01T00:00:00Z',
      },
    ],
    total_count: 1,
    total_size_bytes: 1024,
  })
})

describe('ResourceReadingPage in a shared team (#1714)', () => {
  it('shows "Shared from <team>", hides comments/usage/version history, and keeps attachments download-only', async () => {
    const viewport = mockViewportWidth(1440)
    render(
      <MemoryRouter>
        <ShellProvider>
          <ResourceReadingPage
            title="Engineering Handbook"
            resource={{ kind: 'artifact', id: 'art-1', teamId: SHARED_TEAM.id }}
            versionHistory={{
              currentVersion: 3,
              count: 3,
              to: '/artifacts/p1/handbook/versions',
            }}
            updatedAt="2026-01-02T00:00:00Z"
          >
            <div>Body content</div>
          </ResourceReadingPage>
        </ShellProvider>
      </MemoryRouter>
    )

    expect(screen.getByTestId('shared-from-team-badge')).toHaveTextContent(
      'Shared from Org Brain'
    )
    expect(screen.queryByTestId('comments-panel')).not.toBeInTheDocument()
    expect(mockListComments).not.toHaveBeenCalled()
    expect(screen.queryByTestId('activity-panel')).not.toBeInTheDocument()
    expect(screen.queryByText('v3')).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('version-history-action')
    ).not.toBeInTheDocument()

    await waitFor(() => {
      expect(screen.getByText('handbook.pdf')).toBeInTheDocument()
    })
    expect(
      screen.getByRole('button', { name: 'Download handbook.pdf' })
    ).toBeInTheDocument()
    expect(
      screen.queryByTestId('attachment-add-button')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Delete handbook.pdf' })
    ).not.toBeInTheDocument()
    viewport.restore()
  })
})

import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import type { Mock } from 'vitest'

import { openMoreActions } from '@/components/patterns/reading-page/testing'
import type { Blueprint } from '@/services/blueprintService'
import { storage } from '@/utils/storage'

// The team's status catalog (#1263), settable per test. Empty and answered by
// default — a team with no custom statuses.
const statusCatalog = vi.hoisted(() => ({
  statuses: [] as unknown[],
  isLoading: false,
}))
vi.mock('@/hooks/useStatusCatalog', () => ({
  useStatusCatalog: () => statusCatalog,
}))
afterEach(() => {
  statusCatalog.statuses = []
})

// Mock MarkdownRenderer to avoid marked/DOMPurify JSDOM issues
vi.mock('@/components/MarkdownRenderer', () => ({
  MarkdownRenderer: ({ content }: { content: string }) => (
    <div data-testid="markdown-renderer">{content}</div>
  ),
}))

// Mock TeamContext — stable references to prevent effect re-runs
const mockUseTeam = vi.hoisted(() => vi.fn())
// usePermissions (#225) reads the signed-in user for own-vs-any delete gating.
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

vi.mock('@/services/blueprintService', () => ({
  blueprintService: {
    getBlueprint: vi.fn(),
    getBlueprintVersions: vi.fn().mockResolvedValue({ versions: [] }),
    deleteBlueprint: vi.fn(),
    lockBlueprint: vi.fn(),
    unlockBlueprint: vi.fn(),
    getBlueprintLockHistory: vi.fn().mockResolvedValue([]),
  },
}))

// BlueprintView renders ResourceAttachments, which loads attachments on mount.
vi.mock('@/services/attachmentService', () => ({
  attachmentService: {
    list: vi.fn().mockResolvedValue({
      attachments: [],
      total_count: 0,
      total_size_bytes: 0,
    }),
    upload: vi.fn(),
    remove: vi.fn(),
    download: vi.fn(),
  },
}))

// Mocked only to prove it is never called: the Project row reads the payload's
// `project` summary (#956), where a list lookup was capped at 100 projects.
vi.mock('@/services/projectService', () => ({
  projectService: {
    getProjects: vi.fn(),
  },
}))

vi.mock('@/hooks', () => {
  const showSuccess = vi.fn()
  const trackEvent = vi.fn()
  return {
    useAlerts: () => ({ showSuccess }),
    useAnalytics: () => ({ trackEvent }),
  }
})

vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return {
    useErrorHandler: () => ({ handleError }),
  }
})

import { attachmentService } from '@/services/attachmentService'
import { blueprintService } from '@/services/blueprintService'
import { projectService } from '@/services/projectService'

import { BlueprintView } from '../BlueprintView'

const mockBlueprint: Blueprint = vi.hoisted(() => ({
  last_write_source: null,
  last_write_assistant_name: null,
  lock: null,
  id: 'blueprint-1',
  project_id: 'my-project',
  project: { id: 'my-project', name: 'My Project', slug: 'my-project-slug' },
  slug: 'my-blueprint',
  path: '.claude/commands/my-blueprint.md',
  user_id: 'user-1',
  content: '# Blueprint content',
  created_at: '2024-01-01T00:00:00Z',
  updated_at: '2024-01-02T00:00:00Z',
  status: 'active',
  title: 'My Blueprint Title',
  description: 'A test blueprint',
  type: 'general',
  metadata: {},
  labels: [],
}))

function renderBlueprintView(project = 'my-project', slug = 'my-blueprint') {
  return render(
    <MemoryRouter initialEntries={[`/blueprints/${project}/${slug}`]}>
      <Routes>
        <Route path="/blueprints/:project/:slug" element={<BlueprintView />} />
      </Routes>
    </MemoryRouter>
  )
}

describe('BlueprintView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('when TeamContext is still loading (isLoadingTeam = true)', () => {
    it('shows loading spinner and does not call the service', () => {
      mockUseTeam.mockReturnValue({
        currentTeam: null,
        teams: [],
        isLoading: true,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })

      renderBlueprintView()

      expect(screen.getByText('Loading blueprint…')).toBeInTheDocument()
      expect(blueprintService.getBlueprint).not.toHaveBeenCalled()
    })

    it('does not show "Blueprint not found" while team is loading', () => {
      mockUseTeam.mockReturnValue({
        currentTeam: null,
        teams: [],
        isLoading: true,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })

      renderBlueprintView()

      expect(screen.queryByText('Blueprint not found')).not.toBeInTheDocument()
    })
  })

  describe('when TeamContext finishes loading with a team', () => {
    it('shows a custom status by its display name, once, in the header (#1263)', async () => {
      statusCatalog.statuses = [
        { slug: 'in-review', name: 'In review', is_system: false },
      ]
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue({
        ...mockBlueprint,
        status: 'in-review',
      })
      renderBlueprintView()

      const header = await screen.findByTestId('resource-header-meta')
      expect(within(header).getByText('In review')).toHaveClass('bg-muted')
      // Once: the rail's details no longer repeat what the header shows.
      expect(screen.getAllByText('In review')).toHaveLength(1)
      expect(screen.queryByText('in-review')).not.toBeInTheDocument()
    })

    it('shows the raw slug for a status the catalog no longer has (#1263)', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue({
        ...mockBlueprint,
        status: 'in-review',
      })
      renderBlueprintView()

      const header = await screen.findByTestId('resource-header-meta')
      expect(within(header).getByText('in-review')).toHaveClass('bg-muted')
      expect(screen.getAllByText('in-review')).toHaveLength(1)
    })

    it('renders the standard header: status and updated time, with the slug left to the rail (#902)', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      renderBlueprintView()

      const header = await screen.findByTestId('resource-header-meta')
      // Scoped to the header: the descriptor-generated Metadata section
      // carries its own Status and Slug rows (#903).
      expect(within(header).getByText('Active')).toBeInTheDocument()
      // The slug is a detail: it lives in the rail, not twice on the page.
      expect(
        within(header).queryByRole('button', { name: /Copy slug/ })
      ).not.toBeInTheDocument()
      expect(screen.getAllByText('my-blueprint')).toHaveLength(1)
      expect(within(header).getByText('Updated')).toBeInTheDocument()
      // The description is the lead paragraph beneath the meta line.
      expect(screen.getByTestId('resource-header-summary')).toHaveTextContent(
        'A test blueprint'
      )
    })

    it('loads and renders the blueprint after team resolves', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      renderBlueprintView()

      await waitFor(() => {
        expect(screen.getByText('My Blueprint Title')).toBeInTheDocument()
      })
      expect(blueprintService.getBlueprint).toHaveBeenCalledWith(
        'team-1',
        'my-project',
        'my-blueprint'
      )
      // Attachments panel is wired with owner_type="blueprint" and the blueprint id.
      await waitFor(() => {
        expect(attachmentService.list).toHaveBeenCalledWith(
          'team-1',
          'blueprint',
          'blueprint-1'
        )
      })
    })

    it('links the Metadata Project row from the payload summary without listing projects (#903, #956)', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      renderBlueprintView()

      const link = await screen.findByRole('link', { name: /My Project/ })
      expect(link).toHaveAttribute(
        'href',
        '/teams/team-1/projects/my-project-slug/edit'
      )
      expect(projectService.getProjects).not.toHaveBeenCalled()
    })

    it('shows the canonical path and no provenance when source is absent (#345)', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      renderBlueprintView()

      await waitFor(() => {
        expect(screen.getByText('My Blueprint Title')).toBeInTheDocument()
      })
      // Canonical path is surfaced for every blueprint...
      expect(
        screen.getByText('.claude/commands/my-blueprint.md')
      ).toBeInTheDocument()
      // ...but a VibeXP-authored blueprint (no source) shows no provenance.
      expect(screen.queryByText('Source')).not.toBeInTheDocument()
      expect(screen.queryByText('Imported')).not.toBeInTheDocument()
    })

    it('shows provenance (repo, short commit, imported) for an imported blueprint (#345)', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue({
        ...mockBlueprint,
        source: {
          repo: 'https://github.com/vibexp/vibexp',
          commit_sha: '6706920221608abcdef',
          blob_sha: 'blob123',
          imported_at: '2026-07-19T12:00:00Z',
        },
      })

      renderBlueprintView()

      await waitFor(() => {
        expect(screen.getByText('My Blueprint Title')).toBeInTheDocument()
      })
      // Repo link (protocol stripped for brevity), 7-char commit, imported row.
      expect(screen.getByText('github.com/vibexp/vibexp')).toBeInTheDocument()
      expect(screen.getByText('6706920')).toBeInTheDocument()
      expect(screen.getByText('Imported')).toBeInTheDocument()
    })

    it('shows loading spinner while fetch is in flight', () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockImplementation(
        () => new Promise(() => undefined)
      )

      renderBlueprintView()

      expect(screen.getByText('Loading blueprint…')).toBeInTheDocument()
    })
  })

  describe('direct URL load (simulate isLoadingTeam flipping from true to false)', () => {
    it('loads blueprint after team finishes loading — no "Blueprint not found" flash', async () => {
      // Render once with isLoadingTeam: true, then rerender with isLoadingTeam: false
      // using the SAME router to test the in-component transition (not a remount).
      mockUseTeam.mockReturnValueOnce({
        currentTeam: null,
        teams: [],
        isLoading: true,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      const { rerender } = renderBlueprintView()

      // Team still loading — service must not be called
      expect(blueprintService.getBlueprint).not.toHaveBeenCalled()
      expect(screen.queryByText('Blueprint not found')).not.toBeInTheDocument()

      // Team resolves: update the mock and rerender WITHOUT rebuilding the MemoryRouter
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      rerender(
        <MemoryRouter initialEntries={['/blueprints/my-project/my-blueprint']}>
          <Routes>
            <Route
              path="/blueprints/:project/:slug"
              element={<BlueprintView />}
            />
          </Routes>
        </MemoryRouter>
      )

      await waitFor(() => {
        expect(screen.getByText('My Blueprint Title')).toBeInTheDocument()
      })
      expect(screen.queryByText('Blueprint not found')).not.toBeInTheDocument()
    })
  })

  describe('error handling', () => {
    it('shows "Blueprint not found" when the service throws', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockRejectedValue(
        new Error('Not found')
      )

      renderBlueprintView()

      await waitFor(() => {
        // The not-found state renders both a page heading and an AlertTitle with this text
        const matches = screen.getAllByText('Blueprint not found')
        expect(matches.length).toBeGreaterThan(0)
      })
    })
  })

  describe('genuinely missing resource', () => {
    it('shows not-found state when the team loaded but the blueprint does not exist', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockRejectedValue(
        new Error('Blueprint does not exist')
      )

      renderBlueprintView('no-project', 'no-blueprint')

      await waitFor(() => {
        const matches = screen.getAllByText('Blueprint not found')
        expect(matches.length).toBeGreaterThan(0)
      })
    })
  })

  describe('body view switch (#901)', () => {
    beforeEach(() => {
      storage.clear()
    })

    it('renders the blueprint body through ResourceBody, with a Raw view of the source', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)
      const user = userEvent.setup()
      renderBlueprintView()

      // Rendered by default, through the shared body — not a bare renderer.
      const body = await screen.findByTestId('resource-body')
      expect(within(body).getByTestId('markdown-renderer')).toHaveTextContent(
        '# Blueprint content'
      )

      await user.click(screen.getByRole('tab', { name: 'Raw' }))

      expect(screen.getByTestId('resource-body-raw')).toHaveTextContent(
        '# Blueprint content'
      )
      // Exactly one view is mounted, so the body is never in the DOM twice.
      expect(screen.queryByTestId('markdown-renderer')).not.toBeInTheDocument()
    })
  })
  // The Metadata panel's version-history affordance comes from
  // `useResourceVersions` (#905); these pin this page's own wiring — the route
  // it builds and the count it derives.
  describe('version history', () => {
    beforeEach(() => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)
    })

    it('links the version row to the history, naming the version count', async () => {
      ;(blueprintService.getBlueprintVersions as Mock).mockResolvedValue({
        versions: [
          { id: 'v2', version_number: 2 },
          { id: 'v1', version_number: 1 },
        ],
      })

      renderBlueprintView()

      const link = await screen.findByTestId('metadata-version-history-link')
      // In the rail the version row itself is the link to the history: one
      // row, named for where it goes and how many versions are there.
      expect(link).toHaveAccessibleName('View version history, 2 versions')
      expect(link).toHaveTextContent(/^v\d+/)
      expect(link).toHaveAttribute(
        'href',
        '/blueprints/my-project/my-blueprint/versions'
      )
      expect(blueprintService.getBlueprintVersions).toHaveBeenCalledWith(
        'team-1',
        'my-project',
        'my-blueprint'
      )
    })

    it('hides the version-history footer when there is no history yet', async () => {
      ;(blueprintService.getBlueprintVersions as Mock).mockResolvedValue({
        versions: [],
      })

      renderBlueprintView()

      await waitFor(() => {
        expect(screen.getByText('My Blueprint Title')).toBeInTheDocument()
      })
      expect(
        screen.queryByTestId('metadata-version-history-link')
      ).not.toBeInTheDocument()
    })

    it('keeps the page usable when the versions fetch fails', async () => {
      ;(blueprintService.getBlueprintVersions as Mock).mockRejectedValue(
        new Error('boom')
      )

      renderBlueprintView()

      await waitFor(() => {
        expect(screen.getByText('My Blueprint Title')).toBeInTheDocument()
      })
      expect(
        screen.queryByTestId('metadata-version-history-link')
      ).not.toBeInTheDocument()
    })
  })
  describe('unified taxonomy section (#904)', () => {
    it('renders the metadata bag under the one unified heading', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue({
        ...mockBlueprint,
        metadata: { author: 'ada' },
        subtype: 'rules',
      })

      renderBlueprintView()

      await screen.findByTestId('resource-body')
      expect(screen.getByText('Labels & metadata')).toBeInTheDocument()
      expect(screen.getByText('Subtype')).toBeInTheDocument()
      expect(screen.getByText('rules')).toBeInTheDocument()
      expect(screen.getByText('Author')).toBeInTheDocument()
      expect(screen.getByText('ada')).toBeInTheDocument()
      // The bespoke "Additional data" panel is gone — one heading now.
      expect(screen.queryByText('Additional data')).not.toBeInTheDocument()
    })

    it('renders no section when there is nothing to group by', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team' },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      renderBlueprintView()

      await screen.findByTestId('resource-body')
      expect(screen.queryByText('Labels & metadata')).not.toBeInTheDocument()
      expect(screen.queryByText('Subtype')).not.toBeInTheDocument()
    })
  })

  describe('resource lock (#1291)', () => {
    const setTeam = (permissions: string[]) => {
      mockUseTeam.mockReturnValue({
        currentTeam: { id: 'team-1', name: 'Test Team', permissions },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
    }
    const mockGet = (value: Blueprint) => {
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(value)
    }
    beforeEach(() => {
      ;(blueprintService.getBlueprintLockHistory as Mock).mockResolvedValue([])
    })

    const lockedBy = (userId: string) => ({
      locked_by: { user_id: userId, display_name: 'Ada Lovelace' },
      comment: 'Used by the nightly release agent',
      locked_at: '2026-10-11T10:15:30Z',
    })

    it('offers Lock and Delete on an unlocked blueprint, with no lock row', async () => {
      setTeam(['resource.update.any', 'resource.delete.own'])
      mockGet(mockBlueprint)

      renderBlueprintView()

      await screen.findByTestId('resource-body')
      await openMoreActions()
      expect(screen.getByTestId('lock-blueprint-button')).toBeInTheDocument()
      expect(screen.getByTestId('delete-blueprint-button')).toBeInTheDocument()
      expect(
        screen.queryByTestId('unlock-blueprint-button')
      ).not.toBeInTheDocument()
      expect(screen.queryByText('Locked by')).not.toBeInTheDocument()
    })

    it('shows who locked it and hides Lock, Unlock and Delete from another member', async () => {
      // The reader created the blueprint and may delete their own, so only the
      // lock is hiding Delete here.
      setTeam(['resource.delete.own'])
      mockGet({ ...mockBlueprint, lock: lockedBy('user-2') })

      renderBlueprintView()

      expect(await screen.findByTestId('locked-by')).toHaveTextContent(
        'Ada Lovelace'
      )
      expect(screen.getByText('Locked by')).toBeInTheDocument()
      // The menu is opened first: an action missing from a closed menu proves
      // nothing. (No menu at all means no such action either.)
      await openMoreActions()
      expect(
        screen.queryByTestId('lock-blueprint-button')
      ).not.toBeInTheDocument()
      expect(
        screen.queryByTestId('unlock-blueprint-button')
      ).not.toBeInTheDocument()
      expect(
        screen.queryByTestId('delete-blueprint-button')
      ).not.toBeInTheDocument()
    })

    it('offers Unlock to the locker, still without Delete', async () => {
      setTeam(['resource.delete.own'])
      mockGet({ ...mockBlueprint, lock: lockedBy('user-1') })

      renderBlueprintView()

      await screen.findByTestId('locked-by')
      await openMoreActions()
      expect(screen.getByTestId('unlock-blueprint-button')).toBeInTheDocument()
      expect(
        screen.queryByTestId('delete-blueprint-button')
      ).not.toBeInTheDocument()
    })

    it("offers Unlock on someone else's lock to a holder of resource.unlock.any, read from permissions", async () => {
      setTeam(['resource.unlock.any', 'resource.delete.any'])
      mockGet({ ...mockBlueprint, lock: lockedBy('user-2') })

      renderBlueprintView()

      await screen.findByTestId('locked-by')
      await openMoreActions()
      expect(screen.getByTestId('unlock-blueprint-button')).toBeInTheDocument()
      // Not even resource.delete.any deletes a locked blueprint.
      expect(
        screen.queryByTestId('delete-blueprint-button')
      ).not.toBeInTheDocument()
    })

    it('locks from the dialog and shows the lock without refetching; Delete returns after unlock', async () => {
      const user = userEvent.setup()
      setTeam(['resource.update.any', 'resource.delete.own'])
      mockGet(mockBlueprint)
      ;(blueprintService.lockBlueprint as Mock).mockResolvedValue({
        ...mockBlueprint,
        lock: lockedBy('user-1'),
      })
      ;(blueprintService.unlockBlueprint as Mock).mockResolvedValue(
        mockBlueprint
      )

      renderBlueprintView()

      await screen.findByTestId('resource-body')
      await openMoreActions()
      await user.click(screen.getByTestId('lock-blueprint-button'))
      // The dialog does not submit without a comment.
      expect(screen.getByTestId('confirm-lock-button')).toBeDisabled()
      await user.type(
        screen.getByTestId('lock-comment-input'),
        'Used by the nightly release agent'
      )
      await user.click(screen.getByTestId('confirm-lock-button'))

      expect(await screen.findByTestId('locked-by')).toHaveTextContent(
        'Ada Lovelace'
      )
      expect(blueprintService.lockBlueprint).toHaveBeenCalledWith(
        'team-1',
        'my-project',
        'my-blueprint',
        'Used by the nightly release agent'
      )
      await openMoreActions()
      expect(
        screen.queryByTestId('delete-blueprint-button')
      ).not.toBeInTheDocument()
      expect(
        screen.queryByTestId('lock-blueprint-button')
      ).not.toBeInTheDocument()
      expect(blueprintService.getBlueprint).toHaveBeenCalledTimes(1)

      await user.click(screen.getByTestId('unlock-blueprint-button'))

      await waitFor(() => {
        expect(screen.queryByTestId('locked-by')).not.toBeInTheDocument()
      })
      await openMoreActions()
      expect(screen.getByTestId('delete-blueprint-button')).toBeInTheDocument()
      expect(blueprintService.unlockBlueprint).toHaveBeenCalledWith(
        'team-1',
        'my-project',
        'my-blueprint'
      )
      expect(screen.queryByText('Locked by')).not.toBeInTheDocument()
      expect(blueprintService.getBlueprint).toHaveBeenCalledTimes(1)
    })

    it('lists the lock history in its own section', async () => {
      setTeam([])
      mockGet({ ...mockBlueprint, lock: lockedBy('user-2') })
      ;(blueprintService.getBlueprintLockHistory as Mock).mockResolvedValue([
        {
          id: 'e-2',
          action: 'lock',
          actor: { user_id: 'user-2', display_name: 'Ada Lovelace' },
          comment: 'Used by the nightly release agent',
          created_at: '2026-10-11T10:15:30Z',
        },
        {
          id: 'e-1',
          action: 'unlock',
          actor: null,
          comment: null,
          created_at: '2026-10-10T10:15:30Z',
        },
      ])

      renderBlueprintView()

      const events = await screen.findAllByTestId('lock-history-event')
      expect(blueprintService.getBlueprintLockHistory).toHaveBeenCalledWith(
        'team-1',
        'my-project',
        'my-blueprint'
      )
      expect(events.map(event => event.dataset.action)).toEqual([
        'lock',
        'unlock',
      ])
      expect(events[0]).toHaveTextContent(/Ada Lovelace\s*locked/)
      expect(events[1]).toHaveTextContent(/Deleted user\s*unlocked/)
      expect(
        within(screen.getByTestId('lock-history')).getByText('Lock history')
      ).toBeInTheDocument()
    })
  })

  describe('permission-gated Edit and shared-team read-only mode (#1714)', () => {
    it('gates Edit on resource.update.any, never role', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: {
          id: 'team-1',
          name: 'Test Team',
          role: 'owner',
          access: 'member',
          permissions: [],
        },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      const first = renderBlueprintView()
      await screen.findByTestId('resource-body')
      expect(
        screen.queryByTestId('edit-blueprint-button')
      ).not.toBeInTheDocument()
      first.unmount()

      mockUseTeam.mockReturnValue({
        currentTeam: {
          id: 'team-1',
          name: 'Test Team',
          role: 'member',
          access: 'member',
          permissions: ['resource.update.any'],
        },
        teams: [{ id: 'team-1', name: 'Test Team' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      renderBlueprintView()
      await screen.findByTestId('resource-body')
      expect(screen.getByTestId('edit-blueprint-button')).toBeInTheDocument()
    })

    it('shows "Shared from <team>", renders no write controls, and skips version/lock-history fetches in a shared team', async () => {
      mockUseTeam.mockReturnValue({
        currentTeam: {
          id: 'team-1',
          name: 'Org Brain',
          role: '',
          access: 'shared',
          permissions: [],
        },
        teams: [{ id: 'team-1', name: 'Org Brain' }],
        isLoading: false,
        setCurrentTeam: vi.fn(),
        refreshTeams: vi.fn() as () => Promise<void>,
      })
      ;(blueprintService.getBlueprint as Mock).mockResolvedValue(mockBlueprint)

      renderBlueprintView()
      await screen.findByTestId('resource-body')

      expect(screen.getByTestId('shared-from-team-badge')).toHaveTextContent(
        'Shared from Org Brain'
      )
      expect(
        screen.queryByTestId('edit-blueprint-button')
      ).not.toBeInTheDocument()
      expect(
        screen.queryByTestId('lock-blueprint-button')
      ).not.toBeInTheDocument()
      expect(
        screen.queryByTestId('delete-blueprint-button')
      ).not.toBeInTheDocument()
      expect(blueprintService.getBlueprintVersions).not.toHaveBeenCalled()
      expect(blueprintService.getBlueprintLockHistory).not.toHaveBeenCalled()
    })
  })
})

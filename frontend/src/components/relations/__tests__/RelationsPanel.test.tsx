import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { RelationsPanel } from '@/components/relations/RelationsPanel'
import type { UseRelationsResult } from '@/hooks/useRelations'
import {
  expectNoCardChrome,
  FlatSurface,
} from '@/lib/testing/panelPresentation'
import type { RelatedResource } from '@/services/relationService'

let mockState: UseRelationsResult
vi.mock('@/hooks/useRelations', () => ({
  useRelations: () => mockState,
}))

// Stub the composer — its own suite exercises the matrix picker; here we only
// assert the panel opens it, without pulling in the four resource services.
vi.mock('@/components/relations/RelationComposer', () => ({
  RelationComposer: () => <div data-testid="relation-composer-stub" />,
}))

const grantedPerms = new Set<string>()
let canDismissRet = false
vi.mock('@/hooks/usePermissions', () => ({
  usePermissions: () => ({
    can: (p: string) => grantedPerms.has(p),
    canDeleteResource: () => canDismissRet,
  }),
}))

const showError = vi.fn()
vi.mock('@/hooks', () => ({
  useAlerts: () => ({ showError }),
}))

const mockSetCurrentTeam = vi.fn()
const mockTeams = [
  { id: 'team-1', name: 'Team One', slug: 'team-one' },
  { id: 'shared-team-1', name: 'Org Brain', slug: 'org-brain' },
]
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({
    teams: mockTeams,
    currentTeam: mockTeams[0],
    setCurrentTeam: mockSetCurrentTeam,
    refreshTeams: vi.fn(),
    isLoading: false,
  }),
}))

function makeRelation(
  overrides: Partial<RelatedResource> = {}
): RelatedResource {
  return {
    relation_id: 'r1',
    relation_type: 'governed-by',
    direction: 'outgoing',
    origin: 'ai',
    status: 'suggested',
    resource_type: 'blueprint',
    resource_id: 'b1',
    title: 'Go standards',
    slug: 'go-standards',
    project_id: 'p1',
    created_at: '2026-07-21T09:00:00Z',
    ...overrides,
  }
}

function setState(overrides: Partial<UseRelationsResult> = {}) {
  mockState = {
    relations: [],
    loading: false,
    error: false,
    reload: vi.fn(),
    addRelation: vi.fn().mockResolvedValue(undefined),
    confirmRelation: vi.fn().mockResolvedValue(undefined),
    removeRelation: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  }
}

function renderPanel() {
  return render(
    <MemoryRouter>
      <RelationsPanel teamId="team-1" resourceType="artifact" resourceId="a1" />
    </MemoryRouter>
  )
}

beforeEach(() => {
  grantedPerms.clear()
  canDismissRet = false
  showError.mockClear()
  mockSetCurrentTeam.mockClear()
  setState()
})

test('empty state when there are no relations', () => {
  renderPanel()
  expect(screen.getByText(/no relations yet/i)).toBeInTheDocument()
})

test('renders a row with the direction label and a link to the target', () => {
  setState({ relations: [makeRelation()] })
  renderPanel()
  expect(screen.getByText('governed by')).toBeInTheDocument()
  const link = screen.getByTestId('relation-target-link')
  expect(link).toHaveTextContent('Go standards')
  expect(link).toHaveAttribute('href', '/blueprints/p1/go-standards')
})

test('a suggested ai edge shows the provenance badge', () => {
  setState({ relations: [makeRelation({ status: 'suggested', origin: 'ai' })] })
  renderPanel()
  expect(screen.getByTestId('relation-suggested-badge')).toBeInTheDocument()
})

test('Add button appears only with resource.create', () => {
  renderPanel()
  expect(screen.queryByTestId('relation-add-button')).not.toBeInTheDocument()
  grantedPerms.add('resource.create')
  renderPanel()
  expect(screen.getByTestId('relation-add-button')).toBeInTheDocument()
})

test('Accept confirms; gated on resource.update.any', () => {
  grantedPerms.add('resource.update.any')
  const confirmRelation = vi.fn().mockResolvedValue(undefined)
  setState({
    relations: [makeRelation({ status: 'suggested' })],
    confirmRelation,
  })
  renderPanel()
  fireEvent.click(screen.getByTestId('relation-accept'))
  expect(confirmRelation).toHaveBeenCalledWith('r1')
})

test('Dismiss deletes; gated on canDeleteResource', () => {
  canDismissRet = true
  const removeRelation = vi.fn().mockResolvedValue(undefined)
  setState({
    relations: [makeRelation({ status: 'suggested' })],
    removeRelation,
  })
  renderPanel()
  fireEvent.click(screen.getByTestId('relation-dismiss'))
  expect(removeRelation).toHaveBeenCalledWith('r1')
})

test('confirmed edges show no Accept/Dismiss', () => {
  grantedPerms.add('resource.update.any')
  canDismissRet = true
  setState({
    relations: [makeRelation({ status: 'confirmed', origin: 'human' })],
  })
  renderPanel()
  expect(screen.queryByTestId('relation-accept')).not.toBeInTheDocument()
  expect(screen.queryByTestId('relation-dismiss')).not.toBeInTheDocument()
  expect(
    screen.queryByTestId('relation-suggested-badge')
  ).not.toBeInTheDocument()
})

test('loading shows the skeleton', () => {
  setState({ loading: true })
  renderPanel()
  expect(screen.getByTestId('relations-loading')).toBeInTheDocument()
})

test('error shows a retry that reloads', () => {
  const reload = vi.fn()
  setState({ error: true, reload })
  renderPanel()
  fireEvent.click(screen.getByText('Retry'))
  expect(reload).toHaveBeenCalled()
})

test('clicking Add opens the composer', () => {
  grantedPerms.add('resource.create')
  renderPanel()
  expect(screen.queryByTestId('relation-composer-stub')).not.toBeInTheDocument()
  fireEvent.click(screen.getByTestId('relation-add-button'))
  expect(screen.getByTestId('relation-composer-stub')).toBeInTheDocument()
})

test('a failed confirm surfaces an alert', async () => {
  grantedPerms.add('resource.update.any')
  const confirmRelation = vi.fn().mockRejectedValue(new Error('boom'))
  setState({
    relations: [makeRelation({ status: 'suggested' })],
    confirmRelation,
  })
  renderPanel()
  fireEvent.click(screen.getByTestId('relation-accept'))
  await waitFor(() => {
    expect(showError).toHaveBeenCalled()
  })
})

test('a failed dismiss surfaces an alert', async () => {
  canDismissRet = true
  const removeRelation = vi.fn().mockRejectedValue(new Error('nope'))
  setState({
    relations: [makeRelation({ status: 'suggested' })],
    removeRelation,
  })
  renderPanel()
  fireEvent.click(screen.getByTestId('relation-dismiss'))
  await waitFor(() => {
    expect(showError).toHaveBeenCalled()
  })
})

describe('flat presentation', () => {
  it('paints no card chrome and uses the chip action', () => {
    grantedPerms.add('resource.create')
    render(
      <FlatSurface>
        <MemoryRouter>
          <RelationsPanel
            teamId="team-1"
            resourceType="artifact"
            resourceId="a1"
          />
        </MemoryRouter>
      </FlatSurface>
    )
    const panel = screen.getByTestId('relations-panel')
    expectNoCardChrome(panel)
    expect(panel.className).toBe('')
    const add = screen.getByTestId('relation-add-button')
    expect(add).toHaveClass('text-xs')
    expect(add).not.toHaveClass('h-9')
    expect(screen.getByRole('heading', { name: 'Relations' })).toHaveClass(
      'text-sm'
    )
  })

  it('keeps the card box everywhere else', () => {
    renderPanel()
    expect(screen.getByTestId('relations-panel')).toHaveClass(
      'rounded-lg',
      'border'
    )
  })
})

test('shows source team badge and switches team on plain click only', () => {
  setState({
    relations: [
      makeRelation({
        status: 'confirmed',
        origin: 'human',
        target_team_id: 'shared-team-1',
        target_team_name: 'Org Brain',
      }),
    ],
  })
  renderPanel()
  expect(screen.getByTestId('relation-target-team')).toHaveTextContent(
    'Org Brain'
  )
  const link = screen.getByTestId('relation-target-link')
  expect(link).toHaveTextContent('Go standards')

  // Modified clicks open in a new tab/window and must NOT switch current team.
  fireEvent.click(link, { ctrlKey: true })
  fireEvent.click(link, { metaKey: true })
  fireEvent.click(link, { shiftKey: true })
  fireEvent.click(link, { button: 1 })
  expect(mockSetCurrentTeam).not.toHaveBeenCalled()

  // Plain left click switches active team to the shared target team.
  fireEvent.click(link)
  expect(mockSetCurrentTeam).toHaveBeenCalledTimes(1)
  expect(mockSetCurrentTeam).toHaveBeenCalledWith(mockTeams[1])
})

test('same-team link click does not switch team', () => {
  setState({
    relations: [makeRelation({ status: 'confirmed', origin: 'human' })],
  })
  renderPanel()
  fireEvent.click(screen.getByTestId('relation-target-link'))
  expect(mockSetCurrentTeam).not.toHaveBeenCalled()
})

test('renders unavailable relation with no title, link, or source team', () => {
  setState({
    relations: [
      makeRelation({
        status: 'confirmed',
        origin: 'human',
        title: '',
        slug: undefined,
        project_id: undefined,
        target_team_id: undefined,
        target_team_name: undefined,
        unavailable: true,
      }),
    ],
  })
  renderPanel()
  expect(screen.getByTestId('relation-unavailable')).toHaveTextContent(
    'Unavailable'
  )
  expect(screen.queryByTestId('relation-target-link')).not.toBeInTheDocument()
  expect(screen.queryByTestId('relation-target-team')).not.toBeInTheDocument()
})

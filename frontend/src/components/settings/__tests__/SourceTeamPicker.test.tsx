import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import type { Team } from '@/services/teamService'

const mockUseTeam = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

import { SourceTeamPicker } from '../SourceTeamPicker'

const makeTeam = (id: string, name: string, permissions: string[] = []): Team =>
  ({
    id,
    owner_id: 'owner-1',
    organization_id: 'org-1',
    name,
    slug: name.toLowerCase().replace(/\s+/g, '-'),
    description: '',
    is_personal: false,
    permissions,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  }) as unknown as Team

const destination = makeTeam('team-1', 'Destination Team')
const alpha = makeTeam('team-2', 'Alpha Team', ['team.update'])
const beta = makeTeam('team-3', 'Beta Team', [])
const elsewhere = {
  ...makeTeam('team-4', 'Elsewhere Team'),
  organization_id: 'org-2',
}

// cmdk needs browser APIs jsdom does not provide.
beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue({
    currentTeam: destination,
    teams: [destination, alpha, beta, elsewhere],
    isLoading: false,
    setCurrentTeam: vi.fn(),
    refreshTeams: vi.fn(),
  })
})

function renderPicker() {
  const onChange = vi.fn()
  render(
    <SourceTeamPicker
      destinationTeam={destination}
      value={null}
      onChange={onChange}
      open
      onOpenChange={vi.fn()}
    />
  )
  return { onChange }
}

it('lists the other teams of the organization', async () => {
  renderPicker()

  expect(await screen.findByText('Alpha Team')).toBeInTheDocument()
  expect(screen.getByText('Beta Team')).toBeInTheDocument()
  // The destination would be a 400 (source must differ), so it is never offered.
  expect(screen.queryByText('Destination Team')).not.toBeInTheDocument()
  // Settings are not copied between organizations.
  expect(screen.queryByText('Elsewhere Team')).not.toBeInTheDocument()
  expect(screen.getAllByTestId('source-team-option')).toHaveLength(2)
})

it('reports the picked team to the caller', async () => {
  const user = userEvent.setup()
  const { onChange } = renderPicker()

  await user.click(await screen.findByText('Beta Team'))

  expect(onChange).toHaveBeenCalledWith(beta)
})

it('shows an empty state when the user belongs to no other team', async () => {
  mockUseTeam.mockReturnValue({
    currentTeam: destination,
    teams: [destination],
    isLoading: false,
    setCurrentTeam: vi.fn(),
    refreshTeams: vi.fn(),
  })
  renderPicker()

  expect(await screen.findByText('No other teams found.')).toBeInTheDocument()
})

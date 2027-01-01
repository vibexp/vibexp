import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import type { Team } from '@/services/teamService'

import { TeamTabs } from '../TeamTabs'

function renderAt(path: string, access: Team['access'] = 'member') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <TeamTabs team={{ id: 'team-a', access }} />
    </MemoryRouter>
  )
}

const current = (name: RegExp) =>
  screen.getByRole('link', { name }).getAttribute('aria-current')

describe('TeamTabs', () => {
  it('renders the tab bar as a labelled navigation region', () => {
    renderAt('/teams/team-a')
    expect(
      screen.getByRole('navigation', { name: /team sections/i })
    ).toBeInTheDocument()
  })

  it('marks Overview active on the team index only', () => {
    renderAt('/teams/team-a')
    expect(current(/^overview$/i)).toBe('page')
    expect(current(/^analytics$/i)).toBeNull()
    expect(current(/^settings$/i)).toBeNull()
  })

  it('marks Analytics active on the analytics route, and not Overview', () => {
    renderAt('/teams/team-a/analytics')
    expect(current(/^analytics$/i)).toBe('page')
    // The `end` flag on Overview is what keeps it inactive here - its href is a
    // prefix of this path.
    expect(current(/^overview$/i)).toBeNull()
  })

  it('marks Settings active on the settings route, and not Overview', () => {
    renderAt('/teams/team-a/settings')
    expect(current(/^settings$/i)).toBe('page')
    expect(current(/^overview$/i)).toBeNull()
  })

  it('keeps Settings active on a nested settings path (#540/#541 children)', () => {
    renderAt('/teams/team-a/settings/search')
    expect(current(/^settings$/i)).toBe('page')
  })

  it('shows only Overview and Settings for a team the user manages (#1817)', () => {
    renderAt('/teams/team-a', 'manager')
    expect(screen.getAllByRole('link').map(link => link.textContent)).toEqual([
      'Overview',
      'Settings',
    ])
  })

  it('shows only Overview and Projects for a pure share reader (#1714)', () => {
    renderAt('/teams/team-a', 'shared')
    expect(screen.getAllByRole('link').map(link => link.textContent)).toEqual([
      'Overview',
      'Projects',
    ])
  })

  it('shows Overview, Projects, and Settings (no Analytics) for manager_shared (#1714)', () => {
    renderAt('/teams/team-a', 'manager_shared')
    expect(screen.getAllByRole('link').map(link => link.textContent)).toEqual([
      'Overview',
      'Projects',
      'Settings',
    ])
  })

  it('keeps every tab for a team member', () => {
    renderAt('/teams/team-a', 'member')
    expect(screen.getAllByRole('link')).toHaveLength(4)
  })
})

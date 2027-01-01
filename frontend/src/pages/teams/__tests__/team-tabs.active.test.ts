import { activeTeamTab } from '../team-tabs'

const t1 = { id: 't1', access: 'member' as const }

describe('activeTeamTab', () => {
  it.each([
    ['/teams/t1/projects', 'Projects'],
    ['/teams/t1/projects/p9/edit', 'Projects'],
    ['/teams/t1/analytics', 'Analytics'],
    ['/teams/t1/settings/freshness', 'Settings'],
  ])('finds the tab %s is on', (path, label) => {
    expect(activeTeamTab(t1, path)?.label).toBe(label)
  })

  it('is undefined on the team’s own page: Overview adds no crumb', () => {
    expect(activeTeamTab(t1, '/teams/t1')).toBeUndefined()
  })

  it('does not match another team’s paths or a look-alike prefix', () => {
    expect(activeTeamTab(t1, '/teams/t2/projects')).toBeUndefined()
    expect(activeTeamTab(t1, '/teams/t1/projects-archive')).toBeUndefined()
  })

  it('finds no content tab for a team the user only manages (#1817)', () => {
    const managed = { id: 't1', access: 'manager' as const }
    expect(activeTeamTab(managed, '/teams/t1/projects')).toBeUndefined()
    expect(activeTeamTab(managed, '/teams/t1/settings')?.label).toBe('Settings')
  })

  it('finds Projects but not Analytics or Settings for a share reader (#1714)', () => {
    const shared = { id: 't1', access: 'shared' as const }
    expect(activeTeamTab(shared, '/teams/t1/projects')?.label).toBe('Projects')
    expect(activeTeamTab(shared, '/teams/t1/analytics')).toBeUndefined()
    expect(activeTeamTab(shared, '/teams/t1/settings')).toBeUndefined()
  })
})

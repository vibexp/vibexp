import type { Team } from '@/services/teamService'

import { teamTabsFor } from '../team-tabs'

const teamWithAccess = (id: string, access: Team['access'] = 'member') => ({
  id,
  access,
})

describe('teamTabsFor', () => {
  it('builds every href from the given team id for a member', () => {
    expect(teamTabsFor(teamWithAccess('team-42')).map(t => t.href)).toEqual([
      '/teams/team-42',
      '/teams/team-42/projects',
      '/teams/team-42/analytics',
      '/teams/team-42/settings',
    ])
  })

  it('marks only the Overview tab as an exact match', () => {
    // Without `end`, Overview stays active on /analytics and /settings too,
    // because its href is a prefix of both.
    const tabs = teamTabsFor(teamWithAccess('team-42'))
    expect(tabs.filter(t => t.end).map(t => t.label)).toEqual(['Overview'])
  })

  it('drops Projects and Analytics for a team the user only manages (#1817)', () => {
    expect(
      teamTabsFor(teamWithAccess('team-42', 'manager')).map(t => t.label)
    ).toEqual(['Overview', 'Settings'])
  })

  it('shows Overview and Projects only for a pure share reader (#1714)', () => {
    expect(
      teamTabsFor(teamWithAccess('team-42', 'shared')).map(t => t.label)
    ).toEqual(['Overview', 'Projects'])
  })

  it('shows Overview, Projects, and Settings (no Analytics) for manager_shared (#1714)', () => {
    expect(
      teamTabsFor(teamWithAccess('team-42', 'manager_shared')).map(t => t.label)
    ).toEqual(['Overview', 'Projects', 'Settings'])
  })
})

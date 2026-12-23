import type { TeamPermission } from '@/hooks/usePermissions'

import { teamTabsFor } from '../team-tabs'

const member = (
  id: string,
  permissions: TeamPermission[] = ['resource.create']
) => ({
  id,
  permissions,
})

/** What the server grants an organization admin who is not in the team (#1744). */
const MANAGER_PERMISSIONS: TeamPermission[] = [
  'team.update',
  'team.delete',
  'team.settings.update',
  'member.add',
  'member.remove',
  'member.role.update',
]

describe('teamTabsFor', () => {
  it('builds every href from the given team id', () => {
    expect(teamTabsFor(member('team-42')).map(t => t.href)).toEqual([
      '/teams/team-42',
      '/teams/team-42/projects',
      '/teams/team-42/analytics',
      '/teams/team-42/settings',
    ])
  })

  it('marks only the Overview tab as an exact match', () => {
    // Without `end`, Overview stays active on /analytics and /settings too,
    // because its href is a prefix of both.
    const tabs = teamTabsFor(member('team-42'))
    expect(tabs.filter(t => t.end).map(t => t.label)).toEqual(['Overview'])
  })

  it('drops Projects and Analytics for a team the user only manages (#1817)', () => {
    expect(
      teamTabsFor(member('team-42', MANAGER_PERMISSIONS)).map(t => t.label)
    ).toEqual(['Overview', 'Settings'])
  })

  it('drops them for a team that grants nothing at all', () => {
    expect(teamTabsFor(member('team-42', [])).map(t => t.label)).toEqual([
      'Overview',
      'Settings',
    ])
  })
})

import { describe, expect, it } from 'vitest'

import { invitationDisplay, welcomeName } from '../invitationDisplay'

describe('invitationDisplay', () => {
  it('describes a team invitation by its team', () => {
    expect(invitationDisplay({ team_name: 'Platform', role: 'admin' })).toEqual(
      {
        kind: 'team',
        title: 'Team invitation',
        noun: 'a team',
        name: 'Platform',
        roleLabel: 'Admin',
        teams: [],
      }
    )
  })

  it('describes an organization invitation by the organization and its teams', () => {
    expect(
      invitationDisplay({
        team_name: 'Platform',
        organization_name: 'Acme',
        role: 'member',
        teams: [{ name: 'Platform' }, { name: 'Design' }],
      })
    ).toEqual({
      kind: 'organization',
      title: 'Organization invitation',
      noun: 'an organization',
      name: 'Acme',
      roleLabel: 'Member in the organization',
      teams: ['Platform', 'Design'],
    })
  })

  it('reads the preview team names', () => {
    expect(
      invitationDisplay({ organization_name: 'Acme', team_names: ['Design'] })
        .teams
    ).toEqual(['Design'])
  })

  it('welcomes to the organization, else the team', () => {
    expect(
      welcomeName({ team_name: 'Platform', organization_name: 'Acme' })
    ).toBe('Acme')
    expect(welcomeName({ team_name: 'Platform' })).toBe('Platform')
  })
})

import { describe, expect, it } from 'vitest'

import {
  alreadyInvitedNotice,
  buildInvitationRequest,
} from '../organizationInviteForm'

describe('buildInvitationRequest', () => {
  it('builds the emails, the role and the team assignments', () => {
    expect(
      buildInvitationRequest('a@example.com, b@example.com', 'admin', [
        { key: 1, teamId: 'team-1', role: 'member' },
        { key: 2, teamId: 'team-2', role: 'admin' },
      ])
    ).toEqual({
      ok: true,
      request: {
        emails: ['a@example.com', 'b@example.com'],
        role: 'admin',
        team_assignments: [
          { team_id: 'team-1', role: 'member' },
          { team_id: 'team-2', role: 'admin' },
        ],
      },
    })
  })

  it('rejects an empty list', () => {
    expect(buildInvitationRequest('  ', 'member', [])).toEqual({
      ok: false,
      error: 'Please enter at least one email address',
    })
  })

  it('rejects more than 50 addresses', () => {
    const emails = Array.from(
      { length: 51 },
      (_, i) => `p${String(i)}@example.com`
    ).join('\n')
    expect(buildInvitationRequest(emails, 'member', [])).toEqual({
      ok: false,
      error: 'You can invite at most 50 people at once',
    })
  })

  it('rejects an invalid address', () => {
    const result = buildInvitationRequest('nope', 'member', [])
    expect(result).toEqual({
      ok: false,
      error: 'Invalid email at position 1: nope',
    })
  })

  it('rejects a team row with no team picked', () => {
    expect(
      buildInvitationRequest('a@example.com', 'member', [
        { key: 1, teamId: '', role: 'member' },
      ])
    ).toEqual({
      ok: false,
      error: 'Pick a team for every team row, or remove it',
    })
  })

  it('rejects the same team twice', () => {
    expect(
      buildInvitationRequest('a@example.com', 'member', [
        { key: 1, teamId: 'team-1', role: 'member' },
        { key: 2, teamId: 'team-1', role: 'admin' },
      ])
    ).toEqual({ ok: false, error: 'Each team can be assigned only once' })
  })
})

describe('alreadyInvitedNotice', () => {
  it('speaks of one address', () => {
    expect(alreadyInvitedNotice(['a@example.com'])).toBe(
      'a@example.com already has a pending invitation. Resend or revoke it instead.'
    )
  })

  it('speaks of several addresses', () => {
    expect(alreadyInvitedNotice(['a@example.com', 'b@example.com'])).toBe(
      'a@example.com, b@example.com already have pending invitations. Resend or revoke them instead.'
    )
  })
})

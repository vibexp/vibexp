import { expect, type Page } from '@playwright/test'

/**
 * Organization helpers shared by the specs (#1752, epic #1726).
 *
 * People join a team through an organization invitation that assigns the team
 * (#1742 deprecated the team invitation endpoint, `sendTeamInvitations`). The accept paths
 * after it (`/invitations/pending`, `/invitations/accept/<token>`,
 * `POST /invitations/{token}/accept`) serve organization invitations already,
 * so a spec that invites through `inviteToTeam` keeps exercising them.
 */

export type TeamRole = 'member' | 'admin'

/** The first (on this instance, the only) organization of `page`'s user. */
export async function currentOrganization(
  page: Page
): Promise<{ id: string; name: string }> {
  const response = await page.request.get('/api/v1/auth/me')
  expect(response.ok(), `auth/me failed: ${response.status()}`).toBe(true)
  const { organizations } = (await response.json()) as {
    organizations?: { id: string; name: string }[]
  }
  const organization = organizations?.[0]
  expect(
    organization,
    'the signed-in user belongs to no organization'
  ).toBeTruthy()
  return organization as { id: string; name: string }
}

export async function organizationName(page: Page): Promise<string> {
  return (await currentOrganization(page)).name
}

/**
 * Invites `emails` to the organization as members, each with `teamId` assigned
 * at `teamRole`. The inviter needs `org.member.invite` (an organization owner
 * or admin). An address that already belongs to a member is refused (409), so
 * a spec that adds an existing account to a team uses
 * `POST /api/v1/teams/{id}/members` instead.
 */
export async function inviteToTeam(
  page: Page,
  teamId: string,
  emails: string[],
  teamRole: TeamRole = 'member'
): Promise<void> {
  const { id: organizationId } = await currentOrganization(page)
  const response = await page.request.post(
    `/api/v1/organizations/${organizationId}/invitations`,
    {
      data: {
        emails,
        role: 'member',
        team_assignments: [{ team_id: teamId, role: teamRole }],
      },
    }
  )
  expect(response.ok(), await response.text()).toBe(true)
  const { already_invited } = (await response.json()) as {
    already_invited: string[]
  }
  expect(already_invited, 'addresses already had an invitation').toEqual([])
}

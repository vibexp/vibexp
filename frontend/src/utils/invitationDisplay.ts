/**
 * What an invitation surface shows about the thing being joined (#1750).
 *
 * The invitation payloads carry both shapes: a team invitation names one team,
 * an organization invitation (including a team invitation converted by #1742)
 * names the organization, a role in it and the teams it assigns. Every surface
 * reads this instead of branching on `organization_name` itself.
 */

interface NamedTeam {
  name: string
}

/** The fields the invitation, preview and accept payloads have in common. */
export interface InvitationDisplaySource {
  team_name?: string
  organization_name?: string
  role?: string
  /** The assigned teams, on an invitation or an accept response. */
  teams?: NamedTeam[]
  /** The assigned teams, on the public preview. */
  team_names?: string[]
}

export interface InvitationDisplay {
  kind: 'organization' | 'team'
  /** The card title: "Organization invitation" or "Team invitation". */
  title: string
  /** What is joined, in a sentence: "an organization" or "a team". */
  noun: string
  /** The organization's name, or the team's. */
  name: string
  /** The role, e.g. "Member in the organization" or "Admin". */
  roleLabel: string
  /** The teams an organization invitation assigns; empty for a team one. */
  teams: string[]
}

function capitalize(value: string): string {
  return value.charAt(0).toUpperCase() + value.slice(1)
}

export function invitationDisplay(
  source: InvitationDisplaySource
): InvitationDisplay {
  const role = capitalize(source.role ?? 'member')
  if (source.organization_name) {
    return {
      kind: 'organization',
      title: 'Organization invitation',
      noun: 'an organization',
      name: source.organization_name,
      roleLabel: `${role} in the organization`,
      teams: source.teams?.map(team => team.name) ?? source.team_names ?? [],
    }
  }
  return {
    kind: 'team',
    title: 'Team invitation',
    noun: 'a team',
    name: source.team_name ?? '',
    roleLabel: role,
    teams: [],
  }
}

/** The name a welcome toast greets with after accepting. */
export function welcomeName(source: InvitationDisplaySource): string {
  return source.organization_name ?? source.team_name ?? ''
}

/**
 * The shareable accept link for a pending invitation: the route the
 * invitation email points at, made absolute so an admin can hand it over out
 * of band.
 */
export function invitationAcceptUrl(token: string): string {
  return `${window.location.origin}/invitations/accept/${encodeURIComponent(token)}`
}

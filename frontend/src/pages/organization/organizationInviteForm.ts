import type {
  CreateOrganizationInvitationsRequest,
  OrganizationInvitation,
  OrganizationInvitationRole,
} from '@/services/organizationInvitationService'
import { parseEmails, validateEmails } from '@/utils/inviteEmails'

/** The most addresses one request may carry (the API's `maxItems`). */
export const MAX_INVITE_EMAILS = 50

export const INVITATION_ROLE_LABELS: Record<
  OrganizationInvitationRole,
  string
> = {
  admin: 'Admin',
  member: 'Member',
}

/** One team assignment row of the invite dialog. */
export interface TeamAssignmentRow {
  /** A stable React key: rows are added and removed in any order. */
  key: number
  /** Empty until a team is picked. */
  teamId: string
  role: OrganizationInvitationRole
}

export type InviteFormResult =
  | { ok: true; request: CreateOrganizationInvitationsRequest }
  | { ok: false; error: string }

/**
 * Turns the dialog's fields into the create request, or the message that
 * explains why it cannot be sent.
 */
export function buildInvitationRequest(
  emailsText: string,
  role: OrganizationInvitationRole,
  rows: TeamAssignmentRow[]
): InviteFormResult {
  const emails = parseEmails(emailsText)
  if (emails.length === 0) {
    return { ok: false, error: 'Please enter at least one email address' }
  }
  if (emails.length > MAX_INVITE_EMAILS) {
    return {
      ok: false,
      error: `You can invite at most ${String(MAX_INVITE_EMAILS)} people at once`,
    }
  }
  const validation = validateEmails(emails)
  if (!validation.valid) {
    return { ok: false, error: validation.errors.join('\n') }
  }
  if (rows.some(row => row.teamId === '')) {
    return { ok: false, error: 'Pick a team for every team row, or remove it' }
  }
  const teamIds = rows.map(row => row.teamId)
  if (new Set(teamIds).size !== teamIds.length) {
    return { ok: false, error: 'Each team can be assigned only once' }
  }
  return {
    ok: true,
    request: {
      emails,
      role,
      team_assignments: rows.map(row => ({
        team_id: row.teamId,
        role: row.role,
      })),
    },
  }
}

/** The notice for addresses that already hold a pending invitation. */
export function alreadyInvitedNotice(emails: string[]): string {
  if (emails.length === 1) {
    return `${emails[0]} already has a pending invitation. Resend or revoke it instead.`
  }
  return `${emails.join(', ')} already have pending invitations. Resend or revoke them instead.`
}

/** Whether the invitation's link has run out at `now`. */
export function isExpired(
  invitation: OrganizationInvitation,
  now: number
): boolean {
  return new Date(invitation.expires_at).getTime() <= now
}

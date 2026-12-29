import { KeyRound, Link2 } from 'lucide-react'
import { useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { formatDateTime } from '@/lib/time'
import { toast } from '@/lib/toast'

import { useAccountLinkSettings } from '../account/useAccountLinkSettings'
import type { OrganizationMemberProfile } from './organizationMemberDetailService'
import { organizationMemberDetailService } from './organizationMemberDetailService'

/**
 * What the instance cannot do, said up front where it is known; `null` when
 * nothing known stands in the way.
 */
function disabledReason(
  passwordLogin: boolean | null,
  emailLinks: boolean | null
): string | null {
  if (passwordLogin === false) {
    return 'Links need password sign-in, which is switched off on this instance.'
  }
  if (emailLinks === false) {
    return 'Links are sent by email, and this instance has no email provider.'
  }
  return null
}

/**
 * Emails a member the link that lets them in (#1772): a setup link while they
 * have no way to sign in, a password reset link after that. The link goes to
 * the member only. What the instance cannot do is said up front where it is
 * known; anything else is the server's answer.
 */
export function MemberLinkActions({
  organizationId,
  profile,
}: Readonly<{ organizationId: string; profile: OrganizationMemberProfile }>) {
  const { handleError } = useErrorHandler()
  const { passwordLogin, emailLinks } = useAccountLinkSettings()
  const [open, setOpen] = useState(false)
  const [sending, setSending] = useState(false)

  const { member, needs_setup: setup } = profile
  const noun = setup ? 'setup link' : 'password reset link'
  const unavailable = disabledReason(passwordLogin, emailLinks)
  const Icon = setup ? Link2 : KeyRound

  const send = async () => {
    setSending(true)
    try {
      const { expires_at } = setup
        ? await organizationMemberDetailService.emailSetupLink(
            organizationId,
            member.user_id
          )
        : await organizationMemberDetailService.emailResetLink(
            organizationId,
            member.user_id
          )
      toast.success(
        `Emailed ${member.email} a ${noun}. It works until ${formatDateTime(expires_at)}.`
      )
      setOpen(false)
    } catch (error) {
      handleError(error, `Failed to email the ${noun}`)
    } finally {
      setSending(false)
    }
  }

  return (
    <div className="flex flex-col items-end gap-1">
      <Button
        variant="outline"
        size="sm"
        disabled={unavailable !== null}
        onClick={() => {
          setOpen(true)
        }}
      >
        <Icon className="size-4" aria-hidden />
        Email a {noun}
      </Button>
      {unavailable && (
        <p className="text-muted-foreground text-xs">{unavailable}</p>
      )}
      <ConfirmDialog
        open={open}
        onOpenChange={next => {
          if (!sending) setOpen(next)
        }}
        title={`Email a ${noun}?`}
        description={`${member.email} gets a link that works once. You will not see the link.`}
        confirmLabel="Send email"
        loading={sending}
        onConfirm={send}
      />
    </div>
  )
}

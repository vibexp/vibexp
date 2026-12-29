import { AlertCircle, CheckCircle2 } from 'lucide-react'

import {
  ReadOnlyReason,
  SettingSourceBadge,
} from '@/components/settings/SettingSource'
import { StatusBadge } from '@/components/StatusBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { providerTypeMeta } from '@/features/email-provider/emailProviderForm'
import { canOverride, type SettingSource } from '@/lib/settingInheritance'
import type { EmailProviderView } from '@/services/emailProviderApi'

import { inheritedCopy } from './inheritedCopy'

/**
 * The read-only halves of the email-provider page: the status card every role
 * sees, and the configuration summary shown instead of the form to members.
 *
 * Split out of `EmailProviderManager.tsx` to keep that file under the project's
 * `max-lines` / `max-lines-per-function` limits, which are ERRORS here.
 */

/** What the page says about whose provider this is. */
export interface EmailProviderTexts {
  /** Under the page title. */
  description: string
  /** Why the instance's provider sends when there is no own one. */
  inheriting: string
  /** What configuring a provider changes. */
  configureHint: string
  /** Said when no level has a provider. */
  none: string
  /** The status card's title when there is an own provider. */
  ownTitle: string
  /** Under the provider card's title; the card has the team's copy. */
  providerDescription?: string
  /** Beside the credential while one is stored; same default. */
  storedCredentialHint?: string
  /** What a failing provider means for the owner's mail. */
  failureConsequence: string
  /** `inherited` names the provider that sends the mail afterwards. */
  revertDescription: (inherited: string) => string
}

function formatTimestamp(value: string | null | undefined): string {
  if (!value) return 'unknown time'
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime())
    ? 'unknown time'
    : parsed.toLocaleString()
}

/** The badge beside an inherited provider's title: whose provider sends. */
/** The healthy own provider's description: a past failure first, then what to do next. */
function recoveryHint(
  provider: EmailProviderView,
  readOnlyLegacy: boolean
): string {
  if (provider.last_error) {
    return `An earlier send failed (${provider.last_error}), but the provider has since recovered.`
  }
  if (readOnlyLegacy) {
    return 'Delivery status is updated automatically when mail is sent.'
  }
  return 'Use “Send test email” below to confirm delivery works.'
}

function InheritedSourceBadge({
  provider,
  ownSource,
}: Readonly<{ provider: EmailProviderView; ownSource: SettingSource }>) {
  if (provider.source === 'organization') {
    return <SettingSourceBadge source={provider.source} ownSource={ownSource} />
  }
  if (!provider.effective_from_address) return null
  return <Badge variant="secondary">Instance provider</Badge>
}

/** The status card while the team has no provider of its own. */
function InheritedStatusCard({
  provider,
  ownSource,
  canEdit,
  hideReadOnlyReason = false,
  texts,
}: Readonly<{
  provider: EmailProviderView
  ownSource: SettingSource
  canEdit: boolean
  hideReadOnlyReason?: boolean
  texts: EmailProviderTexts
}>) {
  const { title, description } = inheritedCopy(provider, texts)
  const overridable = canOverride(provider)
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>{title}</CardTitle>
          <InheritedSourceBadge provider={provider} ownSource={ownSource} />
        </div>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        <p className="text-muted-foreground text-sm">
          {provider.effective_from_address ? (
            <>
              Mail is currently sent from{' '}
              <span className="text-foreground font-medium">
                {provider.effective_from_address}
              </span>
              {'. '}
            </>
          ) : (
            'The instance has no email provider either, so no mail is sent. '
          )}
          {canEdit && overridable && texts.configureHint}
        </p>
        {!hideReadOnlyReason && (
          <ReadOnlyReason canEdit overrideAllowed={overridable} />
        )}
      </CardContent>
    </Card>
  )
}

/** The status card for the team's own provider, healthy or failing. */
function OwnStatusCard({
  provider,
  ownSource,
  readOnlyLegacy = false,
  texts,
}: Readonly<{
  provider: EmailProviderView
  ownSource: SettingSource
  readOnlyLegacy?: boolean
  texts: EmailProviderTexts
}>) {
  // `is_healthy` is the verdict, NOT `last_error != null`: the backend keeps the
  // last error after a recovery so it stays readable for diagnosis, so treating
  // its presence as "currently broken" would pin a stale failure to a working
  // provider.
  const healthy = provider.is_healthy !== false

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>{texts.ownTitle}</CardTitle>
          <div className="flex flex-wrap items-center gap-2">
            <SettingSourceBadge
              source={provider.source}
              ownSource={ownSource}
            />
            <Badge variant={healthy ? 'secondary' : 'destructive'}>
              {healthy ? 'Healthy' : 'Delivery failing'}
            </Badge>
          </div>
        </div>
        <CardDescription>
          Sending through{' '}
          {providerTypeMeta(provider.provider_type ?? 'smtp').label} as{' '}
          {provider.effective_from_address}.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {!healthy && provider.last_error && (
          <Alert variant="destructive">
            <AlertCircle className="size-4" />
            <AlertTitle>
              Last delivery failed at {formatTimestamp(provider.last_error_at)}
            </AlertTitle>
            <AlertDescription>
              {provider.last_error}
              <p className="mt-2">{texts.failureConsequence}</p>
            </AlertDescription>
          </Alert>
        )}

        {healthy && (
          <Alert>
            <CheckCircle2 className="size-4" />
            <AlertTitle>
              {provider.last_success_at
                ? `Last delivered successfully at ${formatTimestamp(provider.last_success_at)}`
                : 'No mail sent through this provider yet'}
            </AlertTitle>
            <AlertDescription>
              {recoveryHint(provider, readOnlyLegacy)}
            </AlertDescription>
          </Alert>
        )}
      </CardContent>
    </Card>
  )
}

/**
 * Renders the three states the single GET response can describe: inheriting the
 * instance provider, a healthy own provider, and one whose delivery is failing.
 */
export function StatusCard({
  provider,
  ownSource,
  canEdit,
  hideReadOnlyReason = false,
  readOnlyLegacy = false,
  texts,
}: Readonly<{
  provider: EmailProviderView
  ownSource: SettingSource
  canEdit: boolean
  hideReadOnlyReason?: boolean
  readOnlyLegacy?: boolean
  texts: EmailProviderTexts
}>) {
  if (provider.source !== ownSource) {
    return (
      <InheritedStatusCard
        provider={provider}
        ownSource={ownSource}
        canEdit={canEdit}
        hideReadOnlyReason={hideReadOnlyReason}
        texts={texts}
      />
    )
  }
  return (
    <OwnStatusCard
      provider={provider}
      ownSource={ownSource}
      readOnlyLegacy={readOnlyLegacy}
      texts={texts}
    />
  )
}

/**
 * A provider the team stored before its organization stopped teams from using
 * their own. Removing it always works, so a credential is never stuck here.
 */
export function UnusedProviderCard({
  provider,
  busy,
  onRemove,
}: Readonly<{
  provider: EmailProviderView
  busy: boolean
  /** Left out for a viewer who may not remove it. */
  onRemove?: () => void
}>) {
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>This team&apos;s own provider</CardTitle>
          <StatusBadge tone="warning">Not in use</StatusBadge>
        </div>
        <CardDescription>
          {providerTypeMeta(provider.provider_type ?? 'smtp').label} as{' '}
          {provider.from_address ?? 'an unknown address'}. This legacy provider
          is no longer in use and can be removed.
        </CardDescription>
      </CardHeader>
      {onRemove && (
        <CardContent>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={onRemove}
          >
            Remove it and its credential
          </Button>
        </CardContent>
      )}
    </Card>
  )
}

/**
 * What a member sees in place of the form. Gating here is convenience only —
 * every write is authorized server-side regardless.
 */
export function ReadOnlyCard({
  provider,
  ownSource,
  description = 'Only team owners and admins can change the email provider.',
  onRemove,
  removeLabel = 'Remove provider',
  busy = false,
}: Readonly<{
  provider: EmailProviderView
  ownSource: SettingSource
  description?: string
  onRemove?: () => void
  removeLabel?: string
  busy?: boolean
}>) {
  const rows: { label: string; value: string }[] =
    provider.source === ownSource
      ? [
          {
            label: 'Provider',
            value: providerTypeMeta(provider.provider_type ?? 'smtp').label,
          },
          { label: 'From address', value: provider.from_address ?? '—' },
          { label: 'Display name', value: provider.from_name ?? '—' },
          { label: 'Reply-To', value: provider.reply_to ?? '—' },
          {
            label: 'Credential',
            value: provider.has_credential ? 'Stored' : 'Not set',
          },
        ]
      : [
          {
            label: 'From address',
            value: provider.effective_from_address || '—',
          },
        ]

  return (
    <Card>
      <CardHeader>
        <CardTitle>Configuration</CardTitle>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <dl className="grid gap-3 sm:grid-cols-2">
          {rows.map(row => (
            <div key={row.label} className="space-y-1">
              <dt className="text-muted-foreground text-sm">{row.label}</dt>
              <dd className="text-sm font-medium">{row.value}</dd>
            </div>
          ))}
        </dl>
        {onRemove && (
          <div className="border-t pt-4">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={onRemove}
            >
              {removeLabel}
            </Button>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

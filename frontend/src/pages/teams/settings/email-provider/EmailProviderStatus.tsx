import { AlertCircle, CheckCircle2 } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { providerTypeMeta } from '@/features/email-provider/emailProviderForm'
import type { EmailProviderView } from '@/services/emailProviderApi'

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
  /** The status card's title when there is an own provider. */
  ownTitle: string
  /** Under the provider card's title; the card has the team's copy. */
  providerDescription?: string
  /** Beside the credential while one is stored; same default. */
  storedCredentialHint?: string
  /** What a failing provider means for the owner's mail. */
  failureConsequence: string
  revertDescription: string
}

function formatTimestamp(value: string | null | undefined): string {
  if (!value) return 'unknown time'
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime())
    ? 'unknown time'
    : parsed.toLocaleString()
}

/**
 * Renders the three states the single GET response can describe: inheriting the
 * instance provider, a healthy own provider, and one whose delivery is failing.
 */
export function StatusCard({
  provider,
  texts,
}: Readonly<{ provider: EmailProviderView; texts: EmailProviderTexts }>) {
  if (!provider.configured) {
    return (
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle>Using the instance default</CardTitle>
            <Badge variant="secondary">Instance provider</Badge>
          </div>
          <CardDescription>{texts.inheriting}</CardDescription>
        </CardHeader>
        <CardContent>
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
            {texts.configureHint}
          </p>
        </CardContent>
      </Card>
    )
  }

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
          <Badge variant={healthy ? 'secondary' : 'destructive'}>
            {healthy ? 'Healthy' : 'Delivery failing'}
          </Badge>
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
              {provider.last_error
                ? `An earlier send failed (${provider.last_error}), but the provider has since recovered.`
                : 'Use “Send test email” below to confirm delivery works.'}
            </AlertDescription>
          </Alert>
        )}
      </CardContent>
    </Card>
  )
}

/**
 * What a member sees in place of the form. Gating here is convenience only —
 * every write is authorized server-side regardless.
 */
export function ReadOnlyCard({
  provider,
}: Readonly<{ provider: EmailProviderView }>) {
  const rows: { label: string; value: string }[] = provider.configured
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
    : [{ label: 'From address', value: provider.effective_from_address }]

  return (
    <Card>
      <CardHeader>
        <CardTitle>Configuration</CardTitle>
        <CardDescription>
          Only team owners and admins can change the email provider.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <dl className="grid gap-3 sm:grid-cols-2">
          {rows.map(row => (
            <div key={row.label} className="space-y-1">
              <dt className="text-muted-foreground text-sm">{row.label}</dt>
              <dd className="text-sm font-medium">{row.value}</dd>
            </div>
          ))}
        </dl>
      </CardContent>
    </Card>
  )
}

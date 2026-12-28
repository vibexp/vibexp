import { zodResolver } from '@hookform/resolvers/zod'
import { Info, Loader2, RotateCcw, Send } from 'lucide-react'
import type { ReactNode } from 'react'
import { useCallback, useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { LoadingSpinner } from '@/components/LoadingSpinner'
import { PageHeader } from '@/components/PageHeader'
import { TeamLegacySettingsNotice } from '@/components/settings/SettingSource'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Form } from '@/components/ui/form'
import {
  ProviderCard,
  SenderIdentityCard,
} from '@/features/email-provider/EmailProviderFields'
import {
  type EmailProviderFormValues,
  emailProviderSchema,
  EMPTY_FORM,
  toFormValues,
  toRequest,
} from '@/features/email-provider/emailProviderForm'
import { TestResultAlert } from '@/features/email-provider/TestResultAlert'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { canOverride } from '@/lib/settingInheritance'
import { toast } from '@/lib/toast'
import type {
  EmailProviderApi,
  EmailProviderView,
} from '@/services/emailProviderApi'
import type { TeamEmailProviderTestResponse } from '@/services/emailProviderService'

import {
  type EmailProviderTexts,
  ReadOnlyCard,
  StatusCard,
  UnusedProviderCard,
} from './EmailProviderStatus'
import { revertMessage } from './inheritedCopy'

interface EmailProviderManagerProps {
  /** Must be referentially stable: a new object loads the provider again. */
  api: EmailProviderApi
  /** The `source` that says the provider is the owner's own. */
  ownSource: 'team' | 'organization'
  canEdit: boolean
  /** Whether a blank credential blocks the action, and why. */
  secretRule: (
    action: 'save' | 'test',
    stored: EmailProviderView,
    values: EmailProviderFormValues
  ) => string | null
  texts: EmailProviderTexts
  /** Team settings are read-only and legacy (#2003); only removing stays enabled. */
  readOnlyLegacy?: boolean
  /** Optional banner rendered directly under the page header (#2001). */
  notice?: ReactNode
}

interface LegacyEmailProviderViewProps {
  header: ReactNode
  provider: EmailProviderView
  ownSource: 'team' | 'organization'
  canEdit: boolean
  texts: EmailProviderTexts
  busy: boolean
  inherited: string
  revertDialog: ReactNode
  onRequestRevert: () => void
}

function LegacyEmailProviderView({
  header,
  provider,
  ownSource,
  canEdit,
  texts,
  busy,
  inherited,
  revertDialog,
  onRequestRevert,
}: Readonly<LegacyEmailProviderViewProps>) {
  const overridable = canOverride(provider)
  return (
    <div className="space-y-6">
      {header}
      <TeamLegacySettingsNotice
        hasOwnValue={provider.configured}
        inUse={overridable}
        organizationPath="/organization/settings/email-provider"
        organizationLabel="organization email provider settings"
      />
      <StatusCard
        provider={provider}
        ownSource={ownSource}
        canEdit={false}
        hideReadOnlyReason
        readOnlyLegacy
        texts={texts}
      />
      {provider.configured && !overridable ? (
        <UnusedProviderCard
          provider={provider}
          busy={busy}
          onRemove={canEdit ? onRequestRevert : undefined}
        />
      ) : (
        (provider.configured || Boolean(provider.effective_from_address)) && (
          <ReadOnlyCard
            provider={provider}
            ownSource={ownSource}
            description={
              provider.configured
                ? 'Stored team email provider configuration (read-only). Keys and credentials are never shown.'
                : 'Email delivery settings provided for this team (read-only). Keys and credentials are never shown.'
            }
            onRemove={
              provider.configured && canEdit ? onRequestRevert : undefined
            }
            removeLabel={`Revert to ${inherited}`}
            busy={busy}
          />
        )
      )}
      {revertDialog}
    </div>
  )
}

/**
 * The email-provider page (#506) of a team or an organization, title included.
 *
 * The GET always returns 200 — an owner with no provider is inheriting — so the
 * page renders three states off one response and never handles a 404.
 */
export function EmailProviderManager({
  api,
  ownSource,
  canEdit,
  secretRule,
  texts,
  readOnlyLegacy = false,
  notice,
}: Readonly<EmailProviderManagerProps>) {
  const { handleError } = useErrorHandler()

  const [provider, setProvider] = useState<EmailProviderView | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [reverting, setReverting] = useState(false)
  const [confirmRevert, setConfirmRevert] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [testResult, setTestResult] =
    useState<TeamEmailProviderTestResponse | null>(null)

  const form = useForm<EmailProviderFormValues>({
    resolver: zodResolver(emailProviderSchema),
    defaultValues: EMPTY_FORM,
  })

  const load = useCallback(async (): Promise<void> => {
    try {
      setLoading(true)
      setLoadError(null)
      const response = await api.get()
      setProvider(response)
      // Reset rather than merge: this also blanks `secret` on every load, so an
      // existing provider always starts from "leave blank to keep current".
      form.reset(toFormValues(response))
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Failed to load the email provider'
      )
    } finally {
      setLoading(false)
    }
  }, [api, form])

  useEffect(() => {
    void load()
  }, [load])

  /** Both actions need a valid form; each has its own rule about the secret. */
  const validateFor = async (
    action: 'save' | 'test'
  ): Promise<EmailProviderFormValues | null> => {
    if (!(await form.trigger())) return null
    const values = form.getValues()
    const message = provider && secretRule(action, provider, values)
    if (message) {
      form.setError('secret', { type: 'manual', message })
      return null
    }
    return values
  }

  const handleSave = async () => {
    const values = await validateFor('save')
    if (!values) return
    try {
      setSaving(true)
      setTestResult(null)
      const updated = await api.save(toRequest(values))
      setProvider(updated)
      form.reset(toFormValues(updated))
      toast.success('Email provider saved')
    } catch (err) {
      handleError(err, 'Failed to save the email provider')
    } finally {
      setSaving(false)
    }
  }

  /**
   * Testing is an explicit action, deliberately NOT wired into save (unlike
   * `ModelProviderDialog`'s validate-on-save probe): saving a mail provider
   * must never send mail as a side effect.
   */
  const handleTest = async () => {
    const values = await validateFor('test')
    if (!values) return
    try {
      setTesting(true)
      setTestResult(null)
      const result = await api.test(toRequest(values))
      // A rejected send comes back 200 with is_valid:false — it answers the
      // question that was asked, so it is reported inline, not as an error.
      setTestResult(result)
    } catch (err) {
      handleError(err, 'Failed to send the test email')
    } finally {
      setTesting(false)
    }
  }

  const handleRevert = async () => {
    try {
      setReverting(true)
      await api.remove()
      setConfirmRevert(false)
      setTestResult(null)
      toast.success(revertMessage(provider))
      await load()
    } catch (err) {
      handleError(err, 'Failed to remove the provider')
    } finally {
      setReverting(false)
    }
  }

  const header = (
    <>
      <PageHeader title="Email Provider" description={texts.description} />
      {notice}
    </>
  )

  if (loading) {
    return (
      <div className="space-y-6">
        {header}
        <div className="flex justify-center py-12">
          <LoadingSpinner size="lg" />
        </div>
      </div>
    )
  }

  if (!provider) {
    return (
      <div className="space-y-6">
        {header}
        <Alert variant="destructive">
          <AlertTitle>Error</AlertTitle>
          <AlertDescription>
            {loadError ?? 'Failed to load the email provider'}
          </AlertDescription>
        </Alert>
      </div>
    )
  }

  const busy = saving || testing || reverting
  const inherited = provider.organization_defaults
    ? "the organization's provider"
    : 'the instance default'
  const revertDialog = (
    <ConfirmDialog
      open={confirmRevert}
      onOpenChange={setConfirmRevert}
      title={
        canOverride(provider)
          ? `Revert to ${inherited}?`
          : "Remove this team's own provider?"
      }
      description={
        canOverride(provider)
          ? texts.revertDescription(inherited)
          : 'The stored provider and its credential are deleted. Mail is not affected, because this provider is not in use.'
      }
      confirmLabel={canOverride(provider) ? 'Revert' : 'Remove'}
      variant="destructive"
      loading={reverting}
      onConfirm={handleRevert}
    />
  )

  if (readOnlyLegacy) {
    return (
      <LegacyEmailProviderView
        header={header}
        provider={provider}
        ownSource={ownSource}
        canEdit={canEdit}
        texts={texts}
        busy={busy}
        inherited={inherited}
        revertDialog={revertDialog}
        onRequestRevert={() => {
          setConfirmRevert(true)
        }}
      />
    )
  }

  if (!canOverride(provider)) {
    return (
      <div className="space-y-6">
        {header}
        <StatusCard
          provider={provider}
          ownSource={ownSource}
          canEdit={canEdit}
          texts={texts}
        />
        {provider.configured && (
          <UnusedProviderCard
            provider={provider}
            busy={busy}
            onRemove={
              canEdit
                ? () => {
                    setConfirmRevert(true)
                  }
                : undefined
            }
          />
        )}
        {revertDialog}
      </div>
    )
  }

  if (!canEdit) {
    return (
      <div className="space-y-6">
        {header}
        <StatusCard
          provider={provider}
          ownSource={ownSource}
          canEdit={canEdit}
          texts={texts}
        />
        <ReadOnlyCard provider={provider} ownSource={ownSource} />
      </div>
    )
  }

  return (
    <div className="space-y-6">
      {header}
      <StatusCard
        provider={provider}
        ownSource={ownSource}
        canEdit={canEdit}
        texts={texts}
      />

      <Form {...form}>
        <form
          onSubmit={event => {
            event.preventDefault()
            void handleSave()
          }}
          className="space-y-6"
        >
          <ProviderCard
            form={form}
            busy={busy}
            hasCredential={provider.has_credential}
            description={texts.providerDescription}
            storedCredentialHint={texts.storedCredentialHint}
          />
          <SenderIdentityCard form={form} busy={busy} />

          {testResult && <TestResultAlert result={testResult} />}

          <Card>
            <CardContent className="flex flex-wrap items-center justify-between gap-3 pt-4">
              <p className="text-muted-foreground text-sm">
                <Info className="mr-1 inline size-4 align-text-bottom" />A test
                message goes to your own account address.
              </p>
              <div className="flex flex-wrap gap-2">
                {provider.configured && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={busy}
                    onClick={() => {
                      setConfirmRevert(true)
                    }}
                  >
                    <RotateCcw className="mr-2 size-4" />
                    Revert to {inherited}
                  </Button>
                )}
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={busy}
                  onClick={() => {
                    void handleTest()
                  }}
                >
                  {testing ? (
                    <Loader2 className="mr-2 size-4 animate-spin" />
                  ) : (
                    <Send className="mr-2 size-4" />
                  )}
                  {testing ? 'Sending…' : 'Send test email'}
                </Button>
                <Button type="submit" size="sm" disabled={busy}>
                  {saving ? 'Saving…' : 'Save changes'}
                </Button>
              </div>
            </CardContent>
          </Card>
        </form>
      </Form>

      {revertDialog}
    </div>
  )
}

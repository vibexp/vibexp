import { AlertTriangle, Info, Loader2 } from 'lucide-react'
import { useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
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
import { toast } from '@/lib/toast'
import type { GitHubAppRegistration } from '@/services/githubConnectionApi'

import type { GitHubAccess } from '../githubAccess'
import type { GitHubOwner, GitHubOwnerText } from '../githubOwner'
import { CopyableValue } from './CopyableValue'
import { GitHubAppConfigDialog } from './GitHubAppConfigDialog'
import { GitHubAppPostSaveDialog } from './GitHubAppPostSaveDialog'
import { GitHubAppSetupGuide } from './GitHubAppSetupGuide'
import { describeValidationFailure } from './validationMessages'

export interface GitHubAppConfigCardProps {
  readonly owner: GitHubOwner
  /** The owner's registration, or null when it has none yet. */
  readonly config: GitHubAppRegistration | null
  /** Whose App is in use, and whether the owner may use its own. */
  readonly access: GitHubAccess
  /** Whether the viewer may mutate the registration (owner/admin). */
  readonly canManage: boolean
  /** Team settings are read-only and legacy (#2003); only removing stays enabled. */
  readonly readOnlyLegacy?: boolean
  /** Re-fetch after any mutation. */
  readonly onChanged: () => void | Promise<void>
}

/**
 * A GitHub App registration: the setup guide when there is none, the
 * current state and its controls when there is.
 *
 * Every mutating affordance is gated on `canManage`. That gating is convenience
 * — the server authorizes every write regardless — but offering a member a
 * button that is guaranteed to 403 is its own kind of bug, and the existing
 * provider settings pages do exactly that. This one does not copy them.
 */
export function GitHubAppConfigCard({
  owner,
  config,
  access,
  canManage,
  readOnlyLegacy = false,
  onChanged,
}: GitHubAppConfigCardProps) {
  const { api, text } = owner
  const [dialogOpen, setDialogOpen] = useState(false)
  const [postSave, setPostSave] = useState<{
    webhookUrl: string
    webhookSecret?: string
  } | null>(null)
  const [confirmRotate, setConfirmRotate] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [busy, setBusy] = useState(false)
  const [verifying, setVerifying] = useState(false)

  const handleRotate = async () => {
    setBusy(true)
    try {
      const rotated = await api.rotateWebhookToken()
      setConfirmRotate(false)
      await onChanged()
      setPostSave({ webhookUrl: rotated.webhook_url })
      toast.success('Webhook URL rotated', {
        description: 'Update it on GitHub now, or deliveries will stop.',
      })
    } catch {
      toast.error('Could not rotate the webhook URL')
    } finally {
      setBusy(false)
    }
  }

  const handleDelete = async () => {
    setBusy(true)
    try {
      await api.removeApp()
      setConfirmDelete(false)
      await onChanged()
      toast.success('GitHub App removed')
    } catch {
      toast.error('Could not remove the GitHub App')
    } finally {
      setBusy(false)
    }
  }

  const handleVerify = async () => {
    setVerifying(true)
    try {
      const result = await api.validateApp()
      if (result.is_valid) {
        toast.success('GitHub App verified')
        return
      }
      const failure = describeValidationFailure(
        result.details?.error_details,
        result.message
      )
      toast.error(failure.title, { description: failure.description })
    } catch {
      toast.error('Could not verify the GitHub App')
    } finally {
      setVerifying(false)
    }
  }

  if (!config) {
    return (
      <>
        <GitHubAppSetupCard
          owner={owner}
          access={access}
          canManage={canManage}
          onRegister={() => {
            setDialogOpen(true)
          }}
        />

        {canManage ? (
          <GitHubAppConfigDialog
            open={dialogOpen}
            onOpenChange={setDialogOpen}
            api={api}
            onSaved={async result => {
              await onChanged()
              setPostSave(result)
            }}
          />
        ) : null}

        {postSave ? (
          <GitHubAppPostSaveDialog
            open
            onOpenChange={open => {
              if (!open) setPostSave(null)
            }}
            api={api}
            webhookUrl={postSave.webhookUrl}
            webhookSecret={postSave.webhookSecret}
          />
        ) : null}
      </>
    )
  }

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>GitHub App</CardTitle>
          <CardDescription>{text.app}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <dl className="grid gap-3 sm:grid-cols-2">
            <div>
              <dt className="text-muted-foreground text-sm">App slug</dt>
              <dd className="font-mono text-sm">{config.app_slug}</dd>
            </div>
            <div>
              <dt className="text-muted-foreground text-sm">App ID</dt>
              <dd className="font-mono text-sm">{config.app_id}</dd>
            </div>
            <div>
              <dt className="text-muted-foreground text-sm">Client ID</dt>
              <dd className="font-mono text-sm">{config.client_id}</dd>
            </div>
          </dl>

          <div className="flex flex-wrap gap-2">
            <SecretBadge label="Private key" present={config.has_private_key} />
            <SecretBadge
              label="Client secret"
              present={config.has_client_secret}
            />
            <SecretBadge
              label="Webhook secret"
              present={config.has_webhook_secret}
            />
          </div>

          {access.canUseOwnApp ? (
            <GitHubAppEndpoints
              callbackUrl={owner.callbackUrl}
              config={config}
            />
          ) : (
            <UnusedAppNotice />
          )}

          {canManage ? (
            <GitHubAppActions
              canUseOwnApp={!readOnlyLegacy && access.canUseOwnApp}
              verifying={verifying}
              onEdit={() => {
                setDialogOpen(true)
              }}
              onVerify={() => {
                void handleVerify()
              }}
              onRotate={() => {
                setConfirmRotate(true)
              }}
              onRemove={() => {
                setConfirmDelete(true)
              }}
            />
          ) : (
            <p className="text-muted-foreground text-sm">
              {readOnlyLegacy
                ? 'Only a team owner or admin can remove this GitHub App.'
                : 'Only a team owner or admin can change these settings.'}
            </p>
          )}
        </CardContent>
      </Card>

      {canManage ? (
        <>
          <GitHubAppConfigDialog
            open={dialogOpen}
            onOpenChange={setDialogOpen}
            api={api}
            config={config}
            onSaved={async result => {
              await onChanged()
              if (result.webhookSecret) setPostSave(result)
            }}
          />

          <ConfirmDialog
            open={confirmRotate}
            onOpenChange={setConfirmRotate}
            title="Rotate the webhook URL?"
            description="This mints a new routing token, so the webhook URL changes. GitHub keeps posting to the old URL until you update it there — deliveries stop until you do."
            confirmLabel="Rotate"
            onConfirm={handleRotate}
            loading={busy}
          />

          <ConfirmDialog
            open={confirmDelete}
            onOpenChange={setConfirmDelete}
            title="Remove this GitHub App?"
            description={removeConsequence(text, access)}
            confirmLabel="Remove"
            variant="destructive"
            onConfirm={handleDelete}
            loading={busy}
          />
        </>
      ) : null}

      {postSave ? (
        <GitHubAppPostSaveDialog
          open
          onOpenChange={open => {
            if (!open) setPostSave(null)
          }}
          api={api}
          webhookUrl={postSave.webhookUrl}
          webhookSecret={postSave.webhookSecret}
        />
      ) : null}
    </>
  )
}

function setupDescription(text: GitHubOwnerText, access: GitHubAccess): string {
  if (access.inherited) {
    return 'The team uses the organization’s GitHub App now. As soon as you register one here, it stops using the organization’s, and its repositories are unreachable until you install the new App.'
  }
  if (access.privateWorkspace && text.noAppPrivate) {
    return text.noAppPrivate
  }
  return text.noApp
}

/** What applies once the App is gone. */
function removeConsequence(text: GitHubOwnerText, access: GitHubAccess) {
  if (access.canUseOwnApp) {
    // The status does not say whether the organization has an App while the
    // team uses its own, so the shared-team text names both outcomes.
    return access.privateWorkspace
      ? (text.removeConsequencePrivate ?? text.removeConsequence)
      : text.removeConsequence
  }
  const unused =
    'This App is not in use, so the team loses nothing. Its own installation is disconnected.'
  if (access.privateWorkspace) {
    return `${unused} GitHub stays unavailable in this private workspace.`
  }
  if (access.inherited) {
    return `${unused} The team keeps using the organization’s GitHub App.`
  }
  return `${unused} GitHub stays unavailable to the team until your organization sets up a GitHub App.`
}

/**
 * Set / Not set, never the value. The secrets are write-only by construction —
 * the API has no field that could carry them back — so this is reporting what
 * the server said, not masking something we hold.
 */
function SecretBadge({
  label,
  present,
}: Readonly<{ label: string; present?: boolean }>) {
  return (
    <Badge variant={present ? 'secondary' : 'outline'}>
      {label}: {present ? 'Set' : 'Not set'}
    </Badge>
  )
}

function GitHubAppSetupCard({
  owner,
  access,
  canManage,
  onRegister,
}: Readonly<{
  owner: GitHubOwner
  access: GitHubAccess
  canManage: boolean
  onRegister: () => void
}>) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>
          {access.inherited
            ? 'Use a GitHub App of the team’s own'
            : 'Connect a GitHub App'}
        </CardTitle>
        <CardDescription>
          {setupDescription(owner.text, access)}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        <GitHubAppSetupGuide owner={owner} />
        {canManage ? (
          <Button onClick={onRegister}>Register GitHub App</Button>
        ) : (
          <Alert>
            <AlertTitle>Ask an owner or admin</AlertTitle>
            <AlertDescription>
              Registering a GitHub App needs the permission to manage this team.
            </AlertDescription>
          </Alert>
        )}
      </CardContent>
    </Card>
  )
}

/** What GitHub needs to reach VibeXP. */
function GitHubAppEndpoints({
  callbackUrl,
  config,
}: Readonly<{ callbackUrl: string; config: GitHubAppRegistration }>) {
  return (
    <>
      <CopyableValue label="Callback URL" value={callbackUrl} />

      {config.webhook_url ? (
        <CopyableValue label="Webhook URL" value={config.webhook_url} />
      ) : null}

      {!config.has_webhook_secret ? (
        <Alert variant="destructive">
          <AlertTriangle className="h-4 w-4" />
          <AlertTitle>No webhook secret set</AlertTitle>
          <AlertDescription>
            Installation events cannot be verified until one is configured.
          </AlertDescription>
        </Alert>
      ) : null}
    </>
  )
}

function UnusedAppNotice() {
  return (
    <Alert data-testid="github-app-unused">
      <Info className="size-4" />
      <AlertTitle>This App is not in use</AlertTitle>
      <AlertDescription>
        Your organization does not let teams use a GitHub App of their own. The
        App can only be removed.
      </AlertDescription>
    </Alert>
  )
}

function GitHubAppActions({
  canUseOwnApp,
  verifying,
  onEdit,
  onVerify,
  onRotate,
  onRemove,
}: Readonly<{
  /** Without it, the App can only be removed. */
  canUseOwnApp: boolean
  verifying: boolean
  onEdit: () => void
  onVerify: () => void
  onRotate: () => void
  onRemove: () => void
}>) {
  return (
    <div className="flex flex-wrap gap-2">
      {canUseOwnApp ? (
        <>
          <Button variant="outline" onClick={onEdit}>
            Edit
          </Button>
          <Button variant="outline" onClick={onVerify} disabled={verifying}>
            {verifying ? (
              <>
                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                Verifying…
              </>
            ) : (
              'Verify'
            )}
          </Button>
          <Button variant="outline" onClick={onRotate}>
            Rotate webhook URL
          </Button>
        </>
      ) : null}
      <Button variant="destructive" onClick={onRemove}>
        Remove
      </Button>
    </div>
  )
}

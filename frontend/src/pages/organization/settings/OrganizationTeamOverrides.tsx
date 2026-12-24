import { useEffect, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { PageHeader } from '@/components/PageHeader'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Card, CardContent } from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { toast } from '@/lib/toast'
import {
  type OrganizationOverridePolicy,
  organizationOverridePolicyService,
} from '@/services/organizationOverridePolicyService'
import { getErrorMessage } from '@/utils/errorHandling'

import { OVERRIDE_GROUPS, type OverrideGroupInfo } from './overrideGroups'

type State =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'ready'; policy: OrganizationOverridePolicy }

function GroupRow({
  info,
  allowed,
  disabled,
  onChange,
}: Readonly<{
  info: OverrideGroupInfo
  allowed: boolean
  disabled: boolean
  onChange: (allowed: boolean) => void
}>) {
  const id = `override-${info.group}`
  return (
    <li className="flex items-center justify-between gap-4 py-4">
      <div className="space-y-1">
        <Label htmlFor={id}>{info.label}</Label>
        <p id={`${id}-effect`} className="text-muted-foreground text-sm">
          {allowed ? info.allowed : info.refused}
        </p>
      </div>
      <Switch
        id={id}
        aria-describedby={`${id}-effect`}
        checked={allowed}
        disabled={disabled}
        onCheckedChange={onChange}
      />
    </li>
  )
}

/** What turning a group off does to the teams. A span: it sits in a `<p>`. */
function TurnOffWarning({ info }: Readonly<{ info: OverrideGroupInfo }>) {
  return (
    <span className="block space-y-3">
      <span className="block">
        Teams and private workspaces that have their own {info.noun} stop using
        them. {info.instead}
      </span>
      <span className="block">
        What teams have set is ignored, not deleted. It applies again if you
        turn this back on.
      </span>
      <span className="block">
        While this is off, teams cannot add or change their own {info.noun};
        they can only remove them.
      </span>
    </span>
  )
}

/**
 * Which settings the organization's teams may override (#1764). Turning a group
 * off takes settings away from teams that have their own, so it asks first;
 * turning it on takes nothing away and saves at once.
 */
export function OrganizationTeamOverrides({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { handleError } = useErrorHandler()
  const [state, setState] = useState<State>({ status: 'loading' })
  const [saving, setSaving] = useState(false)
  // The group stays set while the dialog closes, or its text would change on
  // the way out.
  const [turningOff, setTurningOff] = useState(OVERRIDE_GROUPS[0])
  const [confirming, setConfirming] = useState(false)
  const organizationId = organization.id

  useEffect(() => {
    let cancelled = false
    organizationOverridePolicyService
      .get(organizationId)
      .then(policy => {
        if (!cancelled) setState({ status: 'ready', policy })
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setState({ status: 'error', message: getErrorMessage(error) })
        }
      })
    return () => {
      cancelled = true
    }
  }, [organizationId])

  const save = async (info: OverrideGroupInfo, allowed: boolean) => {
    try {
      setSaving(true)
      const policy = await organizationOverridePolicyService.setGroup(
        organizationId,
        info.group,
        allowed
      )
      setState({ status: 'ready', policy })
      toast.success(
        allowed
          ? `Teams can use their own ${info.noun} again`
          : `Teams can no longer use their own ${info.noun}`
      )
    } catch (error) {
      handleError(error, 'Failed to save the team overrides')
    } finally {
      setSaving(false)
      setConfirming(false)
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Team Overrides"
        description="Choose which of the organization's settings a team may replace with its own."
      />

      {state.status === 'loading' && <Skeleton className="h-96 w-full" />}
      {state.status === 'error' && (
        <Alert variant="destructive">
          <AlertTitle>Could not load the team overrides</AlertTitle>
          <AlertDescription>{state.message}</AlertDescription>
        </Alert>
      )}
      {state.status === 'ready' && (
        <Card>
          <CardContent className="px-6 py-2">
            <ul className="divide-y">
              {OVERRIDE_GROUPS.map(info => (
                <GroupRow
                  key={info.group}
                  info={info}
                  allowed={state.policy[info.group]}
                  disabled={saving}
                  onChange={allowed => {
                    if (allowed) {
                      void save(info, true)
                      return
                    }
                    setTurningOff(info)
                    setConfirming(true)
                  }}
                />
              ))}
            </ul>
          </CardContent>
        </Card>
      )}
      <p className="text-muted-foreground text-sm">
        The embedding provider is not listed: the organization always sets it
        for every team.
      </p>

      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={`Stop teams from using their own ${turningOff.noun}?`}
        description={<TurnOffWarning info={turningOff} />}
        confirmLabel="Turn off"
        variant="destructive"
        loading={saving}
        onConfirm={() => save(turningOff, false)}
      />
    </div>
  )
}

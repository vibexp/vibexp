import { AlertTriangle, ArrowRight } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  type AdminOrganization,
  adminOrganizationService,
  type AdminTeamMoveReport,
  type AdminTeamMoveRequest,
} from '@/services/adminOrganizationService'
import { getErrorMessage } from '@/utils/errorHandling'

const SEARCH_IMPACT_LABELS: Record<AdminTeamMoveReport['search'], string> = {
  unchanged: 'Unchanged (destination uses the same embedding model)',
  re_embedding:
    'Re-embedding required (keyword search only until re-embedding finishes)',
  keyword_only: 'Keyword search only (destination has no embedding provider)',
}

/** Shown instead of the form while fewer than two organizations are active. */
function TooFewOrganizationsNotice() {
  return (
    <div className="py-4">
      <Alert>
        <AlertTitle>At least two active organizations required</AlertTitle>
        <AlertDescription>
          Create or reactivate another organization before moving a team.
        </AlertDescription>
      </Alert>
    </div>
  )
}

function MoveTeamDryRunPreview({
  report,
  sourceLabel,
  destinationLabel,
}: Readonly<{
  report: AdminTeamMoveReport
  sourceLabel: string
  destinationLabel: string
}>) {
  const newOwner = report.members.find(m => m.user_id === report.owner_user_id)

  return (
    <div
      className="space-y-3 rounded-lg border bg-muted/30 p-4 text-sm"
      data-testid="move-team-dry-run-report"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="font-medium">
          Dry run: {report.team_name}{' '}
          <span className="font-mono text-xs text-muted-foreground">
            ({report.team_slug})
          </span>
        </div>
        <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span>{sourceLabel}</span>
          <ArrowRight className="size-3.5" aria-hidden />
          <span>{destinationLabel}</span>
        </div>
      </div>

      <dl className="grid gap-2 text-xs sm:grid-cols-2">
        <div>
          <dt className="text-muted-foreground">Members staying</dt>
          <dd className="font-medium">{report.members.length}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground">Members losing access</dt>
          <dd className="font-medium">{report.members_losing_access.length}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground">Resulting owner</dt>
          <dd className="font-medium">
            {newOwner
              ? `${newOwner.name} (${newOwner.email})`
              : report.owner_user_id}
            {report.owner_changed && (
              <Badge variant="outline" className="ml-1.5">
                Changed
              </Badge>
            )}
          </dd>
        </div>
        <div>
          <dt className="text-muted-foreground">Search impact</dt>
          <dd className="font-medium">{SEARCH_IMPACT_LABELS[report.search]}</dd>
        </div>
      </dl>

      {report.members_losing_access.length > 0 && (
        <Alert variant="destructive">
          <AlertTriangle className="size-4" aria-hidden />
          <AlertTitle>
            {report.members_losing_access.length}{' '}
            {report.members_losing_access.length === 1 ? 'member' : 'members'}{' '}
            will lose access
          </AlertTitle>
          <AlertDescription>
            Members who do not belong to the destination organization will lose
            access to this team. Their existing comments and resources stay with
            the team.
          </AlertDescription>
        </Alert>
      )}

      <ul className="space-y-1 text-xs text-muted-foreground">
        {report.members_needing_new_credentials > 0 && (
          <li>
            • {report.members_needing_new_credentials}{' '}
            {report.members_needing_new_credentials === 1
              ? 'member holds'
              : 'members hold'}{' '}
            API keys or MCP connections scoped to the old organization and will
            need new ones.
          </li>
        )}
        {report.ai_summary_provider_cleared && (
          <li>
            • Team AI summary provider will be cleared (it used a provider from
            the old organization).
          </li>
        )}
        {report.inactive_settings.length > 0 && (
          <li>
            • Team overrides becoming inactive:{' '}
            {report.inactive_settings.join(', ')}.
          </li>
        )}
        {report.copied_statuses.length > 0 && (
          <li>
            • {report.copied_statuses.length} custom status
            {report.copied_statuses.length === 1 ? '' : 'es'} will be copied to
            the team.
          </li>
        )}
        {report.copied_types.length > 0 && (
          <li>
            • {report.copied_types.length} custom type
            {report.copied_types.length === 1 ? '' : 's'} will be copied to the
            team.
          </li>
        )}
        {report.invitations_changed > 0 && (
          <li>
            • {report.invitations_changed} pending invitation
            {report.invitations_changed === 1 ? '' : 's'} to the old
            organization will no longer assign this team.
          </li>
        )}
      </ul>
    </div>
  )
}

export interface MoveTeamDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizations: AdminOrganization[]
  totalPages?: number
  initialSourceOrganizationId?: string
  onMoved: (report: AdminTeamMoveReport) => void
}

async function fetchAllOrganizations(): Promise<AdminOrganization[]> {
  const collected: AdminOrganization[] = []
  let currentPage = 1
  for (;;) {
    const res = await adminOrganizationService.listOrganizations({
      page: currentPage,
      limit: 100,
    })
    collected.push(...res.organizations)
    if (currentPage >= res.total_pages) break
    currentPage += 1
  }
  return collected
}

function useMoveTeamOrganizations(
  open: boolean,
  organizations: AdminOrganization[],
  totalPages: number
): {
  allOrganizations: AdminOrganization[]
  loadingOrgs: boolean
  loadError: string | null
} {
  const [loadedOrganizations, setLoadedOrganizations] = useState<
    AdminOrganization[] | null
  >(null)
  const [loadingOrgs, setLoadingOrgs] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)

  useEffect(() => {
    if (!open || totalPages <= 1) {
      setLoadedOrganizations(null)
      setLoadingOrgs(false)
      setLoadError(null)
      return
    }
    let cancelled = false
    setLoadingOrgs(true)
    setLoadError(null)
    fetchAllOrganizations()
      .then(all => {
        if (!cancelled) setLoadedOrganizations(all)
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setLoadError(getErrorMessage(err, 'Failed to load all organizations'))
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingOrgs(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, totalPages])

  return {
    allOrganizations: loadedOrganizations ?? organizations,
    loadingOrgs,
    loadError,
  }
}

export function MoveTeamDialog({
  open,
  onOpenChange,
  organizations,
  totalPages = 1,
  initialSourceOrganizationId,
  onMoved,
}: Readonly<MoveTeamDialogProps>) {
  const { allOrganizations, loadingOrgs, loadError } = useMoveTeamOrganizations(
    open,
    organizations,
    totalPages
  )
  const activeOrganizations = allOrganizations.filter(
    org => org.status === 'active'
  )
  const tooFewOrganizations = activeOrganizations.length < 2

  const [sourceOrgId, setSourceOrgId] = useState('')
  const [teamId, setTeamId] = useState('')
  const [destinationOrgId, setDestinationOrgId] = useState('')
  const [slug, setSlug] = useState('')
  const [ownerUserId, setOwnerUserId] = useState('')
  const [dryRunReport, setDryRunReport] = useState<AdminTeamMoveReport | null>(
    null
  )
  const [previewing, setPreviewing] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const defaultSourceOrgId =
    initialSourceOrganizationId &&
    activeOrganizations.some(org => org.id === initialSourceOrganizationId)
      ? initialSourceOrganizationId
      : (activeOrganizations[0]?.id ?? '')

  useEffect(() => {
    if (open) {
      setSourceOrgId(defaultSourceOrgId)
      setDestinationOrgId('')
      setTeamId('')
      setSlug('')
      setOwnerUserId('')
      setDryRunReport(null)
      setError(null)
      setPreviewing(false)
      setConfirming(false)
    }
  }, [open, defaultSourceOrgId])

  const destinationOptions = activeOrganizations.filter(
    org => org.id !== sourceOrgId
  )

  const resetPreview = () => {
    setDryRunReport(null)
    setError(null)
  }

  const buildRequest = (dryRun: boolean): AdminTeamMoveRequest => {
    const body: AdminTeamMoveRequest = {
      destination_organization_id: destinationOrgId,
      dry_run: dryRun,
    }
    const trimmedSlug = slug.trim()
    if (trimmedSlug) {
      body.slug = trimmedSlug
    }
    const trimmedOwner = ownerUserId.trim()
    if (trimmedOwner) {
      body.owner_user_id = trimmedOwner
    }
    return body
  }

  const handleDryRun = async (e: React.FormEvent) => {
    e.preventDefault()
    const trimmedTeamId = teamId.trim()
    if (!sourceOrgId) {
      setError('Select a source organization.')
      return
    }
    if (!trimmedTeamId) {
      setError('Enter the team ID to move.')
      return
    }
    if (!destinationOrgId) {
      setError('Select a destination organization.')
      return
    }

    setPreviewing(true)
    setError(null)
    setDryRunReport(null)
    try {
      const report = await adminOrganizationService.moveTeam(
        sourceOrgId,
        trimmedTeamId,
        buildRequest(true)
      )
      setDryRunReport(report)
    } catch (err: unknown) {
      setError(getErrorMessage(err, 'Dry run failed'))
    } finally {
      setPreviewing(false)
    }
  }

  const handleConfirm = async () => {
    if (!dryRunReport) return
    setConfirming(true)
    setError(null)
    try {
      const report = await adminOrganizationService.moveTeam(
        sourceOrgId,
        teamId.trim(),
        buildRequest(false)
      )
      onMoved(report)
      onOpenChange(false)
      toast.success(`Team "${report.team_name}" moved`)
    } catch (err: unknown) {
      setError(getErrorMessage(err, 'Failed to move team'))
    } finally {
      setConfirming(false)
    }
  }

  const sourceOrg = allOrganizations.find(org => org.id === sourceOrgId)
  const destinationOrg = allOrganizations.find(
    org => org.id === destinationOrgId
  )

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Move a team</DialogTitle>
          <DialogDescription>
            Move a team from one active organization to another. Run a dry run
            first to review who keeps access and what changes before confirming.
          </DialogDescription>
        </DialogHeader>

        {loadingOrgs && (
          <p className="text-muted-foreground py-4 text-sm">
            Loading organizations…
          </p>
        )}
        {!loadingOrgs && tooFewOrganizations && <TooFewOrganizationsNotice />}
        {!loadingOrgs && !tooFewOrganizations && (
          <form onSubmit={e => void handleDryRun(e)} className="space-y-4 py-2">
            {(error ?? loadError) && (
              <Alert variant="destructive">
                <AlertDescription>{error ?? loadError}</AlertDescription>
              </Alert>
            )}

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2">
                <Label htmlFor="move-team-source">Source organization</Label>
                <Select
                  value={sourceOrgId}
                  onValueChange={value => {
                    setSourceOrgId(value)
                    if (destinationOrgId === value) {
                      setDestinationOrgId('')
                    }
                    resetPreview()
                  }}
                >
                  <SelectTrigger id="move-team-source">
                    <SelectValue placeholder="Select organization" />
                  </SelectTrigger>
                  <SelectContent>
                    {activeOrganizations.map(org => (
                      <SelectItem key={org.id} value={org.id}>
                        {org.name} ({org.slug})
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="space-y-2">
                <Label htmlFor="move-team-destination">
                  Destination organization
                </Label>
                <Select
                  value={destinationOrgId}
                  onValueChange={value => {
                    setDestinationOrgId(value)
                    resetPreview()
                  }}
                >
                  <SelectTrigger id="move-team-destination">
                    <SelectValue placeholder="Select destination" />
                  </SelectTrigger>
                  <SelectContent>
                    {destinationOptions.map(org => (
                      <SelectItem key={org.id} value={org.id}>
                        {org.name} ({org.slug})
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>

            <div className="space-y-2">
              <Label htmlFor="move-team-id">Team ID</Label>
              <Input
                id="move-team-id"
                value={teamId}
                onChange={e => {
                  setTeamId(e.target.value)
                  resetPreview()
                }}
                placeholder="xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx"
                className="font-mono text-sm"
                required
              />
              <p className="text-muted-foreground text-xs">
                Instance admins do not browse organization teams. Enter the team
                UUID provided by the organization.
              </p>
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2">
                <Label htmlFor="move-team-slug">
                  New slug{' '}
                  <span className="text-muted-foreground">(optional)</span>
                </Label>
                <Input
                  id="move-team-slug"
                  value={slug}
                  onChange={e => {
                    setSlug(e.target.value)
                    resetPreview()
                  }}
                  placeholder="Only if slug is taken"
                  maxLength={50}
                  className="font-mono text-sm"
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="move-team-owner">
                  New owner user ID{' '}
                  <span className="text-muted-foreground">(optional)</span>
                </Label>
                <Input
                  id="move-team-owner"
                  value={ownerUserId}
                  onChange={e => {
                    setOwnerUserId(e.target.value)
                    resetPreview()
                  }}
                  placeholder="Only if owner loses access"
                  className="font-mono text-sm"
                />
              </div>
            </div>

            {dryRunReport && (
              <MoveTeamDryRunPreview
                report={dryRunReport}
                sourceLabel={sourceOrg?.name ?? sourceOrgId}
                destinationLabel={destinationOrg?.name ?? destinationOrgId}
              />
            )}

            <DialogFooter className="gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={previewing || confirming}
                onClick={() => {
                  onOpenChange(false)
                }}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant={dryRunReport ? 'outline' : 'default'}
                disabled={previewing || confirming}
              >
                {previewing ? 'Running dry run…' : 'Preview move (dry run)'}
              </Button>
              {dryRunReport && (
                <Button
                  type="button"
                  disabled={previewing || confirming}
                  onClick={() => {
                    void handleConfirm()
                  }}
                >
                  {confirming ? 'Moving…' : 'Confirm move'}
                </Button>
              )}
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

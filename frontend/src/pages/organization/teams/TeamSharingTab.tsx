import { AlertCircle, Globe, Lock, Search, Share2, Users } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { useTeam } from '@/contexts/TeamContext'
import { toast } from '@/lib/toast'
import { cn } from '@/lib/utils'
import { getErrorMessage } from '@/utils/errorHandling'

import type { OrganizationTeam } from '../organizationMembersService'
import { organizationMembersService } from '../organizationMembersService'
import {
  formatTeamSharingLabel,
  type OrganizationTeamSharing,
  organizationTeamSharingService,
  type TeamSharingMode,
  type UpdateOrganizationTeamSharingRequest,
} from '../organizationTeamSharingService'
import { ConfigPanel, ConfigSection } from './ConfigPanel'
import type { TeamConfigTabProps } from './organizationTeamConfigService'

interface TeamSharingTabProps extends TeamConfigTabProps {
  teamName: string
}

interface ModeOption {
  value: TeamSharingMode
  label: string
  description: string
  icon: typeof Lock
}

const MODE_OPTIONS: readonly ModeOption[] = [
  {
    value: 'off',
    label: 'Off',
    description:
      'Not shared with other teams. Only members of this team can read its knowledge.',
    icon: Lock,
  },
  {
    value: 'all',
    label: 'All teams in this organization',
    description:
      'Every member of this organization (including in their private workspace) can read this team.',
    icon: Globe,
  },
  {
    value: 'selected',
    label: 'Selected teams',
    description:
      'Members of the chosen teams in this organization can read this team.',
    icon: Users,
  },
]

function sameSelection(a: readonly string[], b: readonly string[]): boolean {
  const left = new Set(a)
  const right = new Set(b)
  if (left.size !== right.size) return false
  for (const id of left) {
    if (!right.has(id)) return false
  }
  return true
}

function hasChanges(
  persisted: OrganizationTeamSharing | null,
  mode: TeamSharingMode,
  selectedTeamIds: readonly string[]
): boolean {
  if (!persisted) return false
  if (mode !== persisted.mode) return true
  if (mode === 'selected') {
    return !sameSelection(selectedTeamIds, persisted.target_team_ids)
  }
  return false
}

function SelectedTeamsPicker({
  candidateTeams,
  selectedTeamIds,
  disabled,
  onToggleTeam,
}: Readonly<{
  candidateTeams: readonly OrganizationTeam[]
  selectedTeamIds: readonly string[]
  disabled: boolean
  onToggleTeam: (targetId: string) => void
}>) {
  const [search, setSearch] = useState('')
  const selectedSet = useMemo(() => new Set(selectedTeamIds), [selectedTeamIds])
  const filteredTeams = useMemo(() => {
    const query = search.trim().toLowerCase()
    if (!query) return candidateTeams
    return candidateTeams.filter(
      team =>
        team.name.toLowerCase().includes(query) ||
        team.description.toLowerCase().includes(query)
    )
  }, [candidateTeams, search])

  const selectedCount = selectedTeamIds.length
  const selectedCountLabel =
    selectedCount === 1
      ? '1 team selected'
      : `${String(selectedCount)} teams selected`

  return (
    <div
      className="space-y-3 rounded-lg border p-4"
      data-testid="sharing-team-picker"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="text-sm font-medium">Receiving teams</div>
        <span className="text-muted-foreground text-xs tabular-nums">
          {selectedCountLabel}
        </span>
      </div>

      {candidateTeams.length === 0 ? (
        <p className="text-muted-foreground text-sm">
          There are no other teams in this organization to share with.
        </p>
      ) : (
        <>
          <div className="relative">
            <Search
              className="text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2"
              aria-hidden
            />
            <Input
              value={search}
              onChange={event => {
                setSearch(event.target.value)
              }}
              placeholder="Filter organization teams…"
              aria-label="Filter organization teams"
              className="pl-9"
              disabled={disabled}
            />
          </div>

          {filteredTeams.length === 0 ? (
            <p className="text-muted-foreground py-3 text-center text-sm">
              No teams match your search.
            </p>
          ) : (
            <div className="max-h-64 divide-y overflow-y-auto rounded-md border">
              {filteredTeams.map(team => {
                const checkboxId = `share-target-${team.id}`
                const isSelected = selectedSet.has(team.id)
                return (
                  <label
                    key={team.id}
                    htmlFor={checkboxId}
                    className="hover:bg-muted/30 flex cursor-pointer items-start gap-3 px-3 py-2.5"
                  >
                    <Checkbox
                      id={checkboxId}
                      checked={isSelected}
                      disabled={disabled}
                      onCheckedChange={() => {
                        onToggleTeam(team.id)
                      }}
                      className="mt-0.5"
                    />
                    <span className="block min-w-0 flex-1">
                      <span className="block truncate text-sm font-medium">
                        {team.name}
                      </span>
                      {team.description && (
                        <span className="text-muted-foreground line-clamp-1 block text-xs">
                          {team.description}
                        </span>
                      )}
                    </span>
                  </label>
                )
              })}
            </div>
          )}
        </>
      )}
    </div>
  )
}

function ShareAllConfirmDialog({
  open,
  teamName,
  saving,
  onOpenChange,
  onConfirm,
}: Readonly<{
  open: boolean
  teamName: string
  saving: boolean
  onOpenChange: (open: boolean) => void
  onConfirm: () => void
}>) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="confirm-share-all-dialog">
        <DialogHeader>
          <DialogTitle>
            Share {teamName} with all teams in this organization?
          </DialogTitle>
          <DialogDescription>
            Every member of this organization (including in their private
            workspace) will be able to read this team&apos;s prompts,
            blueprints, memories, artifacts, and projects. Writing still
            requires membership in this team.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            disabled={saving}
            onClick={() => {
              onOpenChange(false)
            }}
          >
            Cancel
          </Button>
          <Button
            type="button"
            disabled={saving}
            onClick={onConfirm}
            data-testid="confirm-share-all-button"
          >
            {saving ? 'Sharing…' : 'Share with all teams'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/**
 * Intra-organization read-only sharing controls for one team (#1713).
 * Gated on `org.team.manage` by the enclosing organization route and verified
 * server-side on every request.
 */
export function TeamSharingTab({
  organizationId,
  teamId,
  teamName,
}: Readonly<TeamSharingTabProps>) {
  const { refreshTeams } = useTeam()
  const [persisted, setPersisted] = useState<OrganizationTeamSharing | null>(
    null
  )
  const [candidateTeams, setCandidateTeams] = useState<OrganizationTeam[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const [mode, setMode] = useState<TeamSharingMode>('off')
  const [selectedTeamIds, setSelectedTeamIds] = useState<string[]>([])
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [confirmAllOpen, setConfirmAllOpen] = useState(false)

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setLoadError(null)
    setSaveError(null)

    Promise.all([
      organizationTeamSharingService.get(organizationId, teamId),
      organizationMembersService.listTeams(organizationId),
    ])
      .then(([sharing, teams]) => {
        if (cancelled) return
        setPersisted(sharing)
        setMode(sharing.mode)
        setSelectedTeamIds(sharing.target_team_ids)
        setCandidateTeams(teams.filter(team => team.id !== teamId))
        setLoading(false)
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setLoadError(
          getErrorMessage(error, 'Failed to load team sharing settings')
        )
        setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [organizationId, teamId])

  const dirty = hasChanges(persisted, mode, selectedTeamIds)
  const persistedBadgeLabel = formatTeamSharingLabel(persisted ?? undefined)

  const handleModeChange = (next: TeamSharingMode) => {
    setMode(next)
    setSaveError(null)
  }

  const toggleTeam = (targetId: string) => {
    setSaveError(null)
    setSelectedTeamIds(prev =>
      prev.includes(targetId)
        ? prev.filter(id => id !== targetId)
        : [...prev, targetId]
    )
  }

  const handleReset = () => {
    if (!persisted) return
    setMode(persisted.mode)
    setSelectedTeamIds(persisted.target_team_ids)
    setSaveError(null)
  }

  const performSave = async () => {
    const body: UpdateOrganizationTeamSharingRequest =
      mode === 'selected'
        ? { mode, target_team_ids: selectedTeamIds }
        : { mode }

    try {
      setSaving(true)
      setSaveError(null)
      const updated = await organizationTeamSharingService.update(
        organizationId,
        teamId,
        body
      )
      setPersisted(updated)
      setMode(updated.mode)
      setSelectedTeamIds(updated.target_team_ids)
      setConfirmAllOpen(false)
      toast.success('Team sharing settings saved')
      void refreshTeams()
    } catch (error: unknown) {
      setConfirmAllOpen(false)
      setSaveError(
        getErrorMessage(error, 'Failed to update team sharing settings')
      )
    } finally {
      setSaving(false)
    }
  }

  const handleSaveClick = () => {
    if (mode === 'selected' && selectedTeamIds.length === 0) {
      setSaveError('Select at least one team to share with.')
      return
    }
    if (mode === 'all' && persisted?.mode !== 'all') {
      setConfirmAllOpen(true)
      return
    }
    void performSave()
  }

  return (
    <ConfigPanel
      loading={loading}
      error={loadError}
      errorTitle="Failed to load team sharing settings"
    >
      <ConfigSection
        title="Team sharing"
        aside={
          persistedBadgeLabel ? (
            <Badge
              variant="secondary"
              className="gap-1"
              data-testid="team-sharing-status-badge"
            >
              <Share2 className="size-3" aria-hidden />
              {persistedBadgeLabel}
            </Badge>
          ) : (
            <Badge variant="outline" data-testid="team-sharing-status-badge">
              Not shared
            </Badge>
          )
        }
      >
        <p className="text-muted-foreground text-sm">
          Share this team read-only with other teams in your organization so
          their members can browse and search its knowledge. Writing still
          requires membership in this team.
        </p>

        <fieldset className="space-y-2.5" disabled={saving}>
          <legend className="sr-only">Sharing mode</legend>
          {MODE_OPTIONS.map(option => {
            const Icon = option.icon
            const checked = mode === option.value
            const radioId = `team-sharing-mode-${option.value}`
            return (
              <div
                key={option.value}
                className={cn(
                  'flex items-start gap-3 rounded-lg border p-3.5 transition-colors',
                  checked
                    ? 'border-primary bg-muted/40'
                    : 'border-border hover:bg-muted/20',
                  saving && 'opacity-60'
                )}
              >
                <input
                  id={radioId}
                  type="radio"
                  name="team-sharing-mode"
                  value={option.value}
                  checked={checked}
                  onChange={() => {
                    handleModeChange(option.value)
                  }}
                  className="mt-0.5 size-4 cursor-pointer accent-primary disabled:cursor-not-allowed"
                />
                <label
                  htmlFor={radioId}
                  className={cn(
                    'min-w-0 flex-1 cursor-pointer space-y-0.5',
                    saving && 'cursor-not-allowed'
                  )}
                >
                  <span className="flex items-center gap-2 text-sm font-medium">
                    <Icon
                      className="text-muted-foreground size-4 shrink-0"
                      aria-hidden
                    />
                    {option.label}
                  </span>
                  <span className="text-muted-foreground block text-xs">
                    {option.description}
                  </span>
                </label>
              </div>
            )
          })}
        </fieldset>

        {mode === 'selected' && (
          <SelectedTeamsPicker
            candidateTeams={candidateTeams}
            selectedTeamIds={selectedTeamIds}
            disabled={saving}
            onToggleTeam={toggleTeam}
          />
        )}

        {saveError && (
          <Alert variant="destructive" data-testid="team-sharing-error">
            <AlertCircle className="size-4" />
            <AlertTitle>Could not update sharing</AlertTitle>
            <AlertDescription>{saveError}</AlertDescription>
          </Alert>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
          {dirty && (
            <Button
              type="button"
              variant="outline"
              disabled={saving}
              onClick={handleReset}
            >
              Reset
            </Button>
          )}
          <Button
            type="button"
            disabled={!dirty || saving}
            onClick={handleSaveClick}
            data-testid="save-team-sharing-button"
          >
            {saving ? 'Saving…' : 'Save changes'}
          </Button>
        </div>
      </ConfigSection>

      <ShareAllConfirmDialog
        open={confirmAllOpen}
        teamName={teamName}
        saving={saving}
        onOpenChange={setConfirmAllOpen}
        onConfirm={() => {
          void performSave()
        }}
      />
    </ConfigPanel>
  )
}

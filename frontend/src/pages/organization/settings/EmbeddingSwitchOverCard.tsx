import type { ColumnDef } from '@tanstack/react-table'
import { AlertCircle } from 'lucide-react'
import { useMemo, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ListTable } from '@/components/patterns/list-page'
import type { StatusTone } from '@/components/StatusBadge'
import { StatusBadge } from '@/components/StatusBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'

import type {
  EmbeddingSwitchTeam,
  EmbeddingSwitchWorkspaces,
} from './embeddingProviderService'
import type { SwitchPlan } from './switchOver'
import {
  describeDocuments,
  describePlannedDocuments,
  describeTargets,
  isUnderWay,
  planForAll,
  planForTeam,
} from './switchOver'
import { useSwitchOver } from './useSwitchOver'

const FAILURE_REASONS: Record<
  NonNullable<EmbeddingSwitchTeam['failure_reason']>,
  string
> = {
  provider_rejected:
    'The provider refused the requests. Check the API key and the model.',
  provider_unavailable:
    'The provider could not be reached or returned no usable embeddings.',
  internal_error: 'Something went wrong in VibeXP. Try again.',
}

function teamState(team: EmbeddingSwitchTeam): {
  label: string
  tone: StatusTone
} {
  if (team.status === 'pending') return { label: 'Waiting', tone: 'neutral' }
  if (team.status === 'running') return { label: 'Embedding', tone: 'info' }
  if (team.status === 'failed') return { label: 'Failed', tone: 'destructive' }
  if (team.is_switched) return { label: 'Switched', tone: 'success' }
  return { label: 'Not switched', tone: 'neutral' }
}

function TeamDetail({ team }: Readonly<{ team: EmbeddingSwitchTeam }>) {
  const lines: string[] = []
  if (team.status === 'failed' && team.failure_reason) {
    lines.push(FAILURE_REASONS[team.failure_reason])
  }
  if (!team.is_switched) {
    lines.push(
      team.previous_model
        ? `Until it is switched, it searches with its own model ${team.previous_model}.`
        : 'Until it is switched, it uses keyword search.'
    )
  }
  if (team.skipped_count > 0) {
    lines.push(
      `${describeDocuments(team.skipped_count)} skipped: empty, or refused by the provider.`
    )
  }
  return lines.length === 0 ? null : (
    <div className="text-muted-foreground mt-1 space-y-0.5 text-xs">
      {lines.map(line => (
        <p key={line}>{line}</p>
      ))}
    </div>
  )
}

function actionLabel(team: EmbeddingSwitchTeam): string {
  if (team.status === 'failed') return 'Retry'
  return team.is_switched ? 'Embed missing' : 'Switch'
}

/** The table keys its rows on `id`. */
type TeamRow = EmbeddingSwitchTeam & { id: string }

function buildColumns(
  onStart: (team: EmbeddingSwitchTeam) => void
): ColumnDef<TeamRow>[] {
  return [
    {
      accessorKey: 'name',
      header: 'Team',
      cell: ({ row }) => (
        <div>
          <span className="text-sm font-medium">{row.original.name}</span>
          <TeamDetail team={row.original} />
        </div>
      ),
    },
    {
      id: 'state',
      header: 'State',
      cell: ({ row }) => {
        const { label, tone } = teamState(row.original)
        return <StatusBadge tone={tone}>{label}</StatusBadge>
      },
    },
    {
      id: 'documents',
      header: 'Documents embedded',
      cell: ({ row }) => {
        const { document_count: total, missing_count: missing } = row.original
        return (
          <span className="text-muted-foreground text-sm tabular-nums">
            {`${(total - missing).toLocaleString('en-US')} of ${total.toLocaleString('en-US')}`}
          </span>
        )
      },
    },
    {
      id: 'actions',
      cell: ({ row }) =>
        row.original.can_start ? (
          <div className="flex justify-end">
            <Button
              variant="outline"
              size="sm"
              aria-label={`${actionLabel(row.original)}: ${row.original.name}`}
              onClick={() => {
                onStart(row.original)
              }}
            >
              {actionLabel(row.original)}
            </Button>
          </div>
        ) : null,
    },
  ]
}

function WorkspacesSummary({
  workspaces,
}: Readonly<{ workspaces: EmbeddingSwitchWorkspaces }>) {
  if (workspaces.total_count === 0) return null
  const parts = [
    `${String(workspaces.switched_count)} of ${String(workspaces.total_count)} switched`,
  ]
  if (workspaces.in_progress_count > 0) {
    parts.push(`${String(workspaces.in_progress_count)} in progress`)
  }
  if (workspaces.failed_count > 0) {
    parts.push(`${String(workspaces.failed_count)} failed`)
  }
  parts.push(`${describeDocuments(workspaces.missing_count)} not embedded`)
  return (
    <p className="text-muted-foreground text-sm">
      Private workspaces: {parts.join(', ')}. They are switched together with
      &ldquo;Switch all&rdquo;.
    </p>
  )
}

interface PendingStart {
  teamIds: string[] | null
  title: string
  plan: SwitchPlan
}

/**
 * Moves the organization's teams onto its embedding provider (#1763): what a
 * switch would embed, the start behind a confirmation, and the progress of
 * every team. Mount it only when the organization has a provider, keyed so that
 * a changed provider starts it afresh.
 */
export function EmbeddingSwitchOverCard({
  organizationId,
}: Readonly<{ organizationId: string }>) {
  const { over, error, reload, start } = useSwitchOver(organizationId)
  const { handleError } = useErrorHandler()
  const [pending, setPending] = useState<PendingStart | null>(null)
  const [starting, setStarting] = useState(false)

  const columns = useMemo(
    () =>
      buildColumns(team => {
        setPending({
          teamIds: [team.team_id],
          title: `${actionLabel(team)} ${team.name}?`,
          plan: planForTeam(team),
        })
      }),
    []
  )

  const confirm = async () => {
    if (!pending) return
    setStarting(true)
    try {
      await start(pending.teamIds)
      toast.success('Switch started')
    } catch (err) {
      handleError(err, 'Failed to start the switch')
      void reload()
    } finally {
      setStarting(false)
      setPending(null)
    }
  }

  const all = over ? planForAll(over) : null
  const hasWork = all !== null && all.teams + all.workspaces > 0

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-4 space-y-0">
        <div className="space-y-1.5">
          <CardTitle className="text-base">Teams on this provider</CardTitle>
          <CardDescription data-testid="switch-preview" role="status">
            {hasWork &&
              `Switching all embeds ${describePlannedDocuments(all)} of ${describeTargets(all)}.`}
            {over &&
              !hasWork &&
              (isUnderWay(over)
                ? 'The switch is running. This page follows it.'
                : 'There is nothing to switch.')}
          </CardDescription>
        </div>
        {hasWork && (
          <Button
            onClick={() => {
              setPending({ teamIds: null, title: 'Switch all?', plan: all })
            }}
          >
            Switch all
          </Button>
        )}
      </CardHeader>
      <CardContent className="space-y-4">
        {error && (
          <Alert variant="destructive">
            <AlertCircle className="size-4" />
            <AlertTitle>Couldn&rsquo;t load the state of the teams</AlertTitle>
            <AlertDescription className="space-y-2">
              <p>{error}</p>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  void reload()
                }}
              >
                Try again
              </Button>
            </AlertDescription>
          </Alert>
        )}
        {!over && !error && <Skeleton className="h-24 w-full" />}
        {over && over.teams.length > 0 && (
          <ListTable
            rows={over.teams.map(team => ({ ...team, id: team.team_id }))}
            columns={columns}
          />
        )}
        {over && <WorkspacesSummary workspaces={over.private_workspaces} />}
      </CardContent>

      <ConfirmDialog
        open={pending !== null}
        onOpenChange={open => {
          if (!open && !starting) setPending(null)
        }}
        title={pending?.title ?? ''}
        description={
          pending && (
            <>
              {pending.plan.documents > 0
                ? `This sends ${describePlannedDocuments(pending.plan)} of ${describeTargets(pending.plan)} to the provider, which may charge for it.`
                : `Nothing has to be embedded for ${describeTargets(pending.plan)}.`}{' '}
              Search keeps working meanwhile. Once a team is done it uses the
              organization&apos;s provider, and its own embedding provider is
              deleted.
            </>
          )
        }
        confirmLabel="Start"
        loading={starting}
        onConfirm={confirm}
      />
    </Card>
  )
}

import type {
  EmbeddingSwitchOver,
  EmbeddingSwitchTeam,
} from './embeddingProviderService'

/** What starting the switch of all teams would do. */
export interface SwitchPlan {
  teams: number
  workspaces: number
  documents: number
  /** Whether it can be fewer documents than that. */
  atMost: boolean
}

function inProgress(team: EmbeddingSwitchTeam): boolean {
  return team.status === 'pending' || team.status === 'running'
}

/**
 * Whether a start of all teams includes this one. A switched team that only
 * misses documents the provider refused is left out; naming it tries those
 * again, which is what `can_start` stands for.
 */
function startsWithAll(team: EmbeddingSwitchTeam): boolean {
  return (
    team.can_start &&
    (!team.is_switched ||
      team.status === 'failed' ||
      team.missing_count > team.skipped_count)
  )
}

export function planForAll(over: EmbeddingSwitchOver): SwitchPlan {
  const teams = over.teams.filter(startsWithAll)
  const workspaces = over.private_workspaces
  return {
    teams: teams.length,
    workspaces: workspaces.can_start_count,
    documents:
      teams.reduce((sum, team) => sum + team.missing_count, 0) +
      (workspaces.can_start_count > 0 ? workspaces.missing_count : 0),
    // The workspaces are only known as a sum, which also holds what is missing
    // in those that a start leaves alone.
    atMost:
      workspaces.can_start_count > 0 &&
      workspaces.can_start_count < workspaces.total_count &&
      workspaces.missing_count > 0,
  }
}

export function planForTeam(team: EmbeddingSwitchTeam): SwitchPlan {
  return {
    teams: 1,
    workspaces: 0,
    documents: team.missing_count,
    atMost: false,
  }
}

export function isUnderWay(over: EmbeddingSwitchOver): boolean {
  return (
    over.teams.some(inProgress) || over.private_workspaces.in_progress_count > 0
  )
}

function counted(count: number, singular: string): string {
  return `${count.toLocaleString('en-US')} ${singular}${count === 1 ? '' : 's'}`
}

/** For example "2 teams and 1 private workspace". */
export function describeTargets(plan: SwitchPlan): string {
  return [
    plan.teams > 0 ? counted(plan.teams, 'team') : '',
    plan.workspaces > 0 ? counted(plan.workspaces, 'private workspace') : '',
  ]
    .filter(part => part !== '')
    .join(' and ')
}

export function describeDocuments(count: number): string {
  return counted(count, 'document')
}

/** For example "up to 12 documents". */
export function describePlannedDocuments(plan: SwitchPlan): string {
  return `${plan.atMost ? 'up to ' : ''}${describeDocuments(plan.documents)}`
}

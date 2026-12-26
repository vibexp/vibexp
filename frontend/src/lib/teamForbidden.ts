/**
 * Tells the app that the server refused (403) a request about a team. The HTTP
 * client reports it and `OrganizationProvider` listens, because the reason may
 * be that the team's organization was suspended.
 */
const listeners = new Set<() => void>()

const TEAM_PATH =
  /^\/api\/v1\/(teams\/[^/]+|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})(\/|$)/i

export function onTeamForbidden(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function reportTeamForbidden(url: string, status: number): void {
  if (status !== 403 || !TEAM_PATH.test(new URL(url).pathname)) return
  for (const listener of listeners) listener()
}

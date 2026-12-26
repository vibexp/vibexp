import { onTeamForbidden, reportTeamForbidden } from '../teamForbidden'

const TEAM = '0b9f3f0e-6f0a-4c5e-9d0b-1a2b3c4d5e6f'

it.each([
  [`/api/v1/${TEAM}/prompts?page=1`, 403, true],
  [`/api/v1/teams/${TEAM}`, 403, true],
  [`/api/v1/teams/${TEAM}/members`, 403, true],
  [`/api/v1/${TEAM}/prompts`, 404, false],
  ['/api/v1/teams', 403, false],
  ['/api/v1/auth/me', 403, false],
  [`/api/v1/organizations/${TEAM}/members`, 403, false],
])('%s answered %i: reported %s', (path, status, reported) => {
  const listener = vi.fn()
  const stop = onTeamForbidden(listener)
  reportTeamForbidden(`https://app.example.com${path}`, status)
  stop()
  reportTeamForbidden(`https://app.example.com/api/v1/teams/${TEAM}`, 403)
  expect(listener).toHaveBeenCalledTimes(reported ? 1 : 0)
})

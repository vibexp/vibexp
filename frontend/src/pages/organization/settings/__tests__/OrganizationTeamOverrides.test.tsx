import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'

import { toast } from '@/lib/toast'

import { organization } from '../../__tests__/fixtures'
import { OrganizationTeamOverrides } from '../OrganizationTeamOverrides'
import { OVERRIDE_GROUPS } from '../overrideGroups'

const service = vi.hoisted(() => ({ get: vi.fn(), setGroup: vi.fn() }))
const handleError = vi.hoisted(() => vi.fn())
vi.mock('@/services/organizationOverridePolicyService', () => ({
  organizationOverridePolicyService: service,
}))
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const policy = {
  model_providers: true,
  search: true,
  ai_summary: true,
  email: true,
  github: true,
  freshness: false,
}

async function open() {
  const user = userEvent.setup()
  render(<OrganizationTeamOverrides organization={organization()} />)
  await screen.findAllByRole('switch')
  return user
}

beforeEach(() => {
  vi.clearAllMocks()
  service.get.mockResolvedValue(policy)
})

it('has one switch per group of the policy, each with its effect on teams', async () => {
  await open()
  expect(OVERRIDE_GROUPS.map(g => g.group).sort()).toEqual(
    Object.keys(policy).sort()
  )
  for (const info of OVERRIDE_GROUPS) {
    const control = screen.getByRole('switch', { name: info.label })
    const allowed = policy[info.group]
    expect(control).toHaveAttribute('aria-checked', String(allowed))
    expect(control).toHaveAccessibleDescription(
      allowed ? info.allowed : info.refused
    )
  }
})

it.each(OVERRIDE_GROUPS)(
  'warns that team values will be ignored before it turns $label off',
  async info => {
    const all = { ...policy, freshness: true }
    service.get.mockResolvedValue(all)
    service.setGroup.mockResolvedValue({ ...all, [info.group]: false })
    const user = await open()
    await user.click(screen.getByRole('switch', { name: info.label }))

    const dialog = screen.getByRole('alertdialog', {
      name: `Stop teams from using their own ${info.noun}?`,
    })
    expect(dialog).toHaveTextContent('is ignored, not deleted')
    expect(dialog).toHaveTextContent('they can only remove them')
    expect(dialog).toHaveTextContent(info.instead)
    expect(service.setGroup).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Turn off' }))
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })
    expect(service.setGroup).toHaveBeenCalledExactlyOnceWith(
      'org-1',
      info.group,
      false
    )
    expect(screen.getByRole('switch', { name: info.label })).not.toBeChecked()
  }
)

it('changes nothing when the warning is cancelled', async () => {
  const user = await open()
  await user.click(screen.getByRole('switch', { name: 'Search' }))
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(service.setGroup).not.toHaveBeenCalled()
  expect(screen.getByRole('switch', { name: 'Search' })).toBeChecked()
})

it('turns a group on without asking', async () => {
  service.setGroup.mockResolvedValue({ ...policy, freshness: true })
  const user = await open()
  await user.click(screen.getByRole('switch', { name: 'Resource freshness' }))
  await waitFor(() => {
    expect(
      screen.getByRole('switch', { name: 'Resource freshness' })
    ).toBeChecked()
  })
  expect(service.setGroup).toHaveBeenCalledWith('org-1', 'freshness', true)
  expect(toast.success).toHaveBeenCalledWith(
    'Teams can use their own freshness settings and rules again'
  )
})

it('leaves the switch as it was when saving fails', async () => {
  const error = new Error('broken')
  service.setGroup.mockRejectedValue(error)
  const user = await open()
  await user.click(screen.getByRole('switch', { name: 'Search' }))
  await user.click(screen.getByRole('button', { name: 'Turn off' }))
  await waitFor(() => {
    expect(handleError).toHaveBeenCalledWith(
      error,
      'Failed to save the team overrides'
    )
  })
  expect(toast.success).not.toHaveBeenCalled()
  expect(
    screen.getByRole('switch', { name: 'Search', hidden: true })
  ).toBeChecked()
})

it('shows a failed load and no switch', async () => {
  service.get.mockRejectedValue(new Error('broken'))
  render(<OrganizationTeamOverrides organization={organization()} />)
  expect(
    await screen.findByText('Could not load the team overrides')
  ).toBeInTheDocument()
  expect(screen.queryByRole('switch')).not.toBeInTheDocument()
})

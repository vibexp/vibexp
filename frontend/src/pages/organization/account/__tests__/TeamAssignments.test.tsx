import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'

import { organizationTeamsService } from '../../organizationTeamsService'

vi.mock('../../organizationTeamsService', () => ({
  organizationTeamsService: { list: vi.fn() },
}))

import { type TeamAssignment, TeamAssignments } from '../TeamAssignments'

const service = vi.mocked(organizationTeamsService)

function team(id: string, name: string) {
  return { id, name, slug: id } as never
}

function Harness({
  errors,
  onValue,
}: Readonly<{
  errors?: Record<string, string>
  onValue?: (value: TeamAssignment[]) => void
}>) {
  const [value, setValue] = useState<TeamAssignment[]>([])
  return (
    <TeamAssignments
      organizationId="org-1"
      value={value}
      onChange={next => {
        setValue(next)
        onValue?.(next)
      }}
      errors={errors}
    />
  )
}

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

beforeEach(() => {
  vi.clearAllMocks()
  service.list.mockResolvedValue({
    teams: [team('t-1', 'Engineering'), team('t-3', 'Design')],
    page: 1,
    total_pages: 1,
  } as never)
})

async function addTeam(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(screen.getByRole('button', { name: 'Add a team' }))
  await user.click(await screen.findByRole('option', { name }))
}

describe('TeamAssignments', () => {
  it('does not search teams until a team is being added', () => {
    render(<Harness />)
    expect(service.list).not.toHaveBeenCalled()
  })

  it("adds the organization's teams as members and lets the role and the row change", async () => {
    const onValue = vi.fn()
    const user = userEvent.setup()
    render(<Harness onValue={onValue} />)

    await user.click(screen.getByRole('button', { name: 'Add a team' }))
    expect(
      await screen.findByRole('option', { name: 'Engineering' })
    ).toBeVisible()
    expect(service.list).toHaveBeenCalledWith(
      'org-1',
      expect.objectContaining({ page: 1 })
    )
    await user.click(screen.getByRole('option', { name: 'Engineering' }))
    await addTeam(user, 'Design')

    const rows = within(screen.getByTestId('team-assignments')).getAllByRole(
      'listitem'
    )
    expect(rows).toHaveLength(2)
    await user.click(
      within(
        screen.getByRole('radiogroup', { name: 'Role in Design' })
      ).getByRole('radio', { name: 'Admin' })
    )
    expect(onValue).toHaveBeenLastCalledWith([
      { team_id: 't-1', team_name: 'Engineering', role: 'member' },
      { team_id: 't-3', team_name: 'Design', role: 'admin' },
    ])

    // A chosen team is not offered again.
    await user.click(screen.getByRole('button', { name: 'Add a team' }))
    await screen.findByText('No teams to add.')

    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: 'Remove Engineering' }))
    await waitFor(() => {
      expect(onValue).toHaveBeenLastCalledWith([
        { team_id: 't-3', team_name: 'Design', role: 'admin' },
      ])
    })
  })

  it("shows the server's refusal on its row", async () => {
    const user = userEvent.setup()
    render(<Harness errors={{ 't-1': 'This team cannot be used' }} />)
    await addTeam(user, 'Engineering')

    expect(
      within(screen.getByTestId('team-assignments')).getByRole('alert')
    ).toHaveTextContent('This team cannot be used')
  })
})

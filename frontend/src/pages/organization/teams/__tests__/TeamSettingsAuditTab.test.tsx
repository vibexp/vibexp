import { fireEvent, render, screen } from '@testing-library/react'

const mockList = vi.hoisted(() => vi.fn())
vi.mock('../organizationTeamConfigService', () => ({
  organizationTeamConfigService: {
    listSettingsAudit: (...args: unknown[]) => mockList(...args),
  },
}))

import { TeamSettingsAuditTab } from '../TeamSettingsAuditTab'
import {
  auditPage,
  expectNoSentinel,
  expectReadOnly,
  withSentinels,
} from './teamConfigFixtures'

beforeEach(() => {
  vi.clearAllMocks()
})

it('shows a loading skeleton while the request is pending', () => {
  mockList.mockReturnValue(new Promise(() => {}))
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)
  expect(screen.getByTestId('config-loading')).toBeInTheDocument()
})

it('shows an error alert when the request fails', async () => {
  mockList.mockRejectedValue(new Error('audit down'))
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)
  expect(
    await screen.findByText('Failed to load the settings audit log')
  ).toBeInTheDocument()
})

it('shows the empty state', async () => {
  mockList.mockResolvedValue(
    auditPage({ entries: [], total_count: 0, total_pages: 0 })
  )
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)
  expect(await screen.findByTestId('config-empty')).toHaveTextContent(
    'Nothing has been copied into this team, and none of its custom statuses have changed.'
  )
})

it('renders allowlisted detail fields only, never raw detail', async () => {
  const page = auditPage()
  mockList.mockResolvedValue(
    withSentinels({
      ...page,
      entries: page.entries.map(entry =>
        withSentinels({ ...entry, detail: withSentinels(entry.detail) })
      ),
    })
  )
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)

  expect(await screen.findByText('Copied OpenAI')).toBeInTheDocument()
  expect(mockList).toHaveBeenCalledWith('org-1', 't1', { page: 1, limit: 20 })
  expect(screen.getAllByTestId('settings-audit-row')).toHaveLength(2)
  expect(screen.getByText('Model provider')).toBeInTheDocument()
  expect(screen.getByText('Platform')).toBeInTheDocument()
  expect(screen.getByText('Included an API key')).toBeInTheDocument()
  expect(screen.getByText('2 types: runbook, adr')).toBeInTheDocument()
  expect(screen.getByText('Deleted team 9b8c7d6e')).toBeInTheDocument()
  expect(screen.getByText('Deleted user')).toBeInTheDocument()
  // Previous + Next are the only controls.
  expectReadOnly(2)
  expectNoSentinel()
})

it('pages with Next and Previous', async () => {
  mockList.mockResolvedValue(auditPage())
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)

  const prev = await screen.findByRole('button', { name: 'Previous' })
  expect(prev).toBeDisabled()

  fireEvent.click(screen.getByRole('button', { name: 'Next' }))
  expect(await screen.findByText(/Page 2 of 3/)).toBeInTheDocument()
  expect(mockList).toHaveBeenLastCalledWith('org-1', 't1', {
    page: 2,
    limit: 20,
  })

  fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
  expect(await screen.findByText(/Page 1 of 3/)).toBeInTheDocument()
  expect(mockList).toHaveBeenLastCalledWith('org-1', 't1', {
    page: 1,
    limit: 20,
  })
})

it('disables Next on the last page', async () => {
  mockList.mockResolvedValue(auditPage({ total_pages: 1 }))
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)
  expect(await screen.findByRole('button', { name: 'Next' })).toBeDisabled()
})

it('keeps a way back when a later page fails to load', async () => {
  mockList
    .mockResolvedValueOnce(auditPage())
    .mockRejectedValueOnce(new Error('page 2 down'))
    .mockResolvedValueOnce(auditPage())
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)

  fireEvent.click(await screen.findByRole('button', { name: 'Next' }))
  expect(await screen.findByText('page 2 down')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled()

  fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
  expect(await screen.findByText('Copied OpenAI')).toBeInTheDocument()
  expect(mockList).toHaveBeenLastCalledWith('org-1', 't1', {
    page: 1,
    limit: 20,
  })
})

// A status change is not a copy (#1265): it has no source team, and its detail
// has none of the copy surfaces' keys.
it('describes a custom status entry and shows no source team for it', async () => {
  mockList.mockResolvedValue(
    auditPage({
      entries: [
        {
          id: 'a3',
          surface: 'custom_statuses',
          actor_user_id: 'u1',
          actor_name: 'Alice',
          source_team_id: null,
          source_team_name: null,
          source_resource_id: null,
          created_resource_id: null,
          detail: {
            action: 'deleted',
            resource_type: 'prompt',
            slug: 'in-review',
            name: 'In review',
            reassigned_count: 3,
            reassigned_to: 'draft',
          },
          created_at: '2026-10-10T00:00:00Z',
        },
      ],
      total_count: 1,
      total_pages: 1,
    })
  )
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)

  const row = await screen.findByTestId('settings-audit-row')
  expect(row).toHaveTextContent('Statuses')
  expect(row).toHaveTextContent(
    'Deleted prompt status "In review" — 3 moved to draft'
  )
  expect(row).not.toHaveTextContent('Unknown team')
  expect(row).not.toHaveTextContent('Unnamed')
})

it('uses the singular for one entry', async () => {
  const page = auditPage()
  mockList.mockResolvedValue({
    ...page,
    entries: page.entries.slice(0, 1),
    total_count: 1,
    total_pages: 1,
  })
  render(<TeamSettingsAuditTab organizationId="org-1" teamId="t1" />)

  expect(await screen.findByText('Page 1 of 1 · 1 entry')).toBeInTheDocument()
})

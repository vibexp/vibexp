import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'

import type { OrganizationMemberInsights } from '../organizationMemberDetailService'

const svc = vi.hoisted(() => ({
  getInsights: vi.fn(),
  getCreationMetrics: vi.fn(),
  getAccessMetrics: vi.fn(),
}))
vi.mock('../organizationMemberDetailService', () => ({
  organizationMemberDetailService: svc,
}))

// recharts' ResponsiveContainer measures its parent, which has no layout in
// jsdom. Render children with a fixed size so the chart mounts deterministically.
vi.mock('recharts', async () => {
  const actual = await vi.importActual('recharts')
  return {
    ...actual,
    ResponsiveContainer: ({ children }: { children: ReactNode }) => (
      <div style={{ width: 400, height: 180 }}>{children}</div>
    ),
  }
})

import { MemberOverviewTab } from '../MemberOverviewTab'

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

function counts(overrides: Partial<OrganizationMemberInsights['totals']> = {}) {
  return {
    prompts: 0,
    memories: 0,
    artifacts: 0,
    blueprints: 0,
    agents: 0,
    feeds: 0,
    feed_items: 0,
    comments: 0,
    attachments: 0,
    total: 0,
    ...overrides,
  }
}

const INSIGHTS: OrganizationMemberInsights = {
  user_id: 'u1',
  totals: counts({ prompts: 12, memories: 3, total: 15 }),
  teams: [
    {
      team_id: 't1',
      team_name: 'Engineering',
      is_member: true,
      counts: counts({ prompts: 12, memories: 3, total: 15 }),
    },
  ],
}

function range(extra: object = {}) {
  return {
    from: '2026-08-26T00:00:00Z',
    to: '2026-09-25T00:00:00Z',
    granularity: 'day',
    ...extra,
  }
}

function renderTab() {
  return render(
    <MemoryRouter>
      <MemberOverviewTab organizationId="org-1" userId="u1" />
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  svc.getInsights.mockResolvedValue(INSIGHTS)
  svc.getCreationMetrics.mockResolvedValue(
    range({
      series: [
        {
          bucket: '2026-09-20T00:00:00Z',
          prompts: 2,
          memories: 0,
          artifacts: 0,
          blueprints: 0,
          agents: 0,
          feeds: 0,
          feed_items: 0,
          comments: 0,
          attachments: 0,
        },
      ],
    })
  )
  svc.getAccessMetrics.mockResolvedValue(
    range({
      access_by_source: [
        { bucket: '2026-09-20T00:00:00Z', source: 'mcp', count: 7 },
      ],
      earliest_retained_at: '2026-06-01T00:00:00Z',
    })
  )
})

it('renders count cards, breakdowns and the access note', async () => {
  renderTab()

  expect(await screen.findByTestId('count-total')).toHaveTextContent('15')
  expect(screen.getByTestId('count-prompts')).toHaveTextContent('12')
  expect(screen.getByTestId('count-memories')).toHaveTextContent('3')
  expect(screen.getByTestId('count-feed_items')).toHaveTextContent('0')
  expect(svc.getInsights).toHaveBeenCalledWith('org-1', 'u1')

  expect(screen.getByText('By type')).toBeInTheDocument()
  expect(screen.getByText('By team')).toBeInTheDocument()
  // The organization's insights carry no projects.
  expect(screen.queryByText('By project')).not.toBeInTheDocument()

  expect(
    await screen.findByText(/Access events are retained from/)
  ).toBeInTheDocument()
})

it('sends the same range to both range-bound requests', async () => {
  renderTab()
  await screen.findByText(/Access events are retained from/)

  // No range picked yet: no bounds, so the API applies its default.
  const initial = { from: undefined, to: undefined, granularity: 'day' }
  expect(svc.getCreationMetrics).toHaveBeenCalledWith('org-1', 'u1', initial)
  expect(svc.getAccessMetrics).toHaveBeenCalledWith('org-1', 'u1', initial)
})

it('refetches both range-bound panels when the granularity changes', async () => {
  renderTab()
  await screen.findByText(/Access events are retained from/)

  await userEvent.click(screen.getByRole('combobox', { name: 'Bucket size' }))
  await userEvent.click(await screen.findByRole('option', { name: 'Weekly' }))

  await waitFor(() => {
    expect(svc.getCreationMetrics).toHaveBeenLastCalledWith('org-1', 'u1', {
      from: undefined,
      to: undefined,
      granularity: 'week',
    })
  })
  expect(svc.getAccessMetrics).toHaveBeenLastCalledWith('org-1', 'u1', {
    from: undefined,
    to: undefined,
    granularity: 'week',
  })
  expect(svc.getCreationMetrics).toHaveBeenCalledTimes(2)
  expect(svc.getAccessMetrics).toHaveBeenCalledTimes(2)
  // Insights are range-independent and are not refetched.
  expect(svc.getInsights).toHaveBeenCalledTimes(1)
})

it('refetches both range-bound panels with identical bounds when a preset is picked', async () => {
  renderTab()
  await screen.findByText(/Access events are retained from/)

  await userEvent.click(
    screen.getByRole('button', { name: /Activity date range/ })
  )
  await userEvent.click(await screen.findByRole('button', { name: /7 days/ }))

  await waitFor(() => {
    expect(svc.getCreationMetrics).toHaveBeenCalledTimes(2)
  })
  const [, , creationParams] = svc.getCreationMetrics.mock.lastCall as [
    string,
    string,
    { from?: string; to?: string },
  ]
  const [, , accessParams] = svc.getAccessMetrics.mock.lastCall as [
    string,
    string,
    { from?: string; to?: string },
  ]
  expect(creationParams.from).toEqual(expect.any(String))
  expect(creationParams.to).toEqual(expect.any(String))
  expect(accessParams).toEqual(creationParams)
})

it('keeps the other panels when one series fails', async () => {
  svc.getAccessMetrics.mockRejectedValue(new Error('access series down'))
  renderTab()

  expect(await screen.findByText('access series down')).toBeInTheDocument()
  expect(screen.getByTestId('count-total')).toHaveTextContent('15')
  expect(screen.getByText('Resources created')).toBeInTheDocument()
})

it('shows the insights error and keeps the charts', async () => {
  svc.getInsights.mockRejectedValue(new Error('counts down'))
  renderTab()

  expect(
    await screen.findByText('Failed to load resource counts')
  ).toBeInTheDocument()
  expect(screen.getByText('Resources created')).toBeInTheDocument()
})

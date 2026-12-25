import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'

import type { AdminProjectDetail } from '@/services/adminService'

const svc = vi.hoisted(() => ({
  getCreationMetrics: vi.fn(),
  getAccessMetrics: vi.fn(),
}))
vi.mock('../organizationProjectsService', () => ({
  organizationProjectsService: svc,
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

import { ProjectOverviewTab } from '../ProjectOverviewTab'

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

const COUNTS: AdminProjectDetail['resource_counts'] = {
  prompts: 12,
  artifacts: 4,
  memories: 27,
  blueprints: 3,
  feed_items: 8,
  total: 54,
}

function range(extra: object = {}) {
  return {
    from: '2026-08-26T00:00:00Z',
    to: '2026-09-25T00:00:00Z',
    granularity: 'day',
    ...extra,
  }
}

function renderTab(counts = COUNTS) {
  return render(
    <MemoryRouter>
      <ProjectOverviewTab
        organizationId="org-1"
        projectId="p1"
        resourceCounts={counts}
      />
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  svc.getCreationMetrics.mockResolvedValue(
    range({
      series: [
        {
          bucket: '2026-09-20T00:00:00Z',
          prompts: 2,
          memories: 1,
          artifacts: 0,
          blueprints: 0,
          feed_items: 0,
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

it('renders the breakdown from the counts, and the charts', async () => {
  renderTab()

  expect(screen.getByText('By type')).toBeInTheDocument()
  // Every project-scoped type, labelled; the total is the headline, not a row.
  for (const label of [
    'Prompts',
    'Memories',
    'Artifacts',
    'Blueprints',
    'Feed items',
  ]) {
    expect(screen.getAllByText(label).length).toBeGreaterThan(0)
  }
  expect(screen.getByText('Resources created')).toBeInTheDocument()
  expect(screen.getByText('Resource access by source')).toBeInTheDocument()
  expect(
    await screen.findByText(/Access events are retained from/)
  ).toBeInTheDocument()
})

it('sends the same range to both range-bound requests', async () => {
  renderTab()
  await screen.findByText(/Access events are retained from/)

  // No range picked yet: no bounds, so the API applies its default.
  const initial = { from: undefined, to: undefined, granularity: 'day' }
  expect(svc.getCreationMetrics).toHaveBeenCalledWith('org-1', 'p1', initial)
  expect(svc.getAccessMetrics).toHaveBeenCalledWith('org-1', 'p1', initial)
})

it('refetches both range-bound panels when the granularity changes', async () => {
  renderTab()
  await screen.findByText(/Access events are retained from/)

  await userEvent.click(screen.getByRole('combobox', { name: 'Bucket size' }))
  await userEvent.click(await screen.findByRole('option', { name: 'Weekly' }))

  const week = { from: undefined, to: undefined, granularity: 'week' }
  await waitFor(() => {
    expect(svc.getCreationMetrics).toHaveBeenLastCalledWith('org-1', 'p1', week)
  })
  expect(svc.getAccessMetrics).toHaveBeenLastCalledWith('org-1', 'p1', week)
  expect(svc.getCreationMetrics).toHaveBeenCalledTimes(2)
  expect(svc.getAccessMetrics).toHaveBeenCalledTimes(2)
})

it('refetches both range-bound panels with identical bounds when a preset is picked', async () => {
  renderTab()
  await screen.findByText(/Access events are retained from/)

  await userEvent.click(
    screen.getByRole('button', { name: /Project activity date range/ })
  )
  await userEvent.click(await screen.findByRole('button', { name: /7 days/ }))

  await waitFor(() => {
    expect(svc.getCreationMetrics).toHaveBeenCalledTimes(2)
  })
  const [, , creationParams] = svc.getCreationMetrics.mock.lastCall as [
    string,
    string,
    { from?: string; to?: string; granularity: string },
  ]
  const [, , accessParams] = svc.getAccessMetrics.mock.lastCall as [
    string,
    string,
    { from?: string; to?: string },
  ]
  expect(creationParams.from).toEqual(expect.any(String))
  expect(creationParams.to).toEqual(expect.any(String))
  expect(creationParams.granularity).toBe('day')
  expect(accessParams).toEqual(creationParams)
})

it('keeps the other panels when one series fails', async () => {
  svc.getAccessMetrics.mockRejectedValue(new Error('access series down'))
  renderTab()

  expect(await screen.findByText('access series down')).toBeInTheDocument()
  expect(screen.getByText('Resources created')).toBeInTheDocument()
  expect(screen.getByText('By type')).toBeInTheDocument()
})

it('shows the empty states', async () => {
  svc.getAccessMetrics.mockResolvedValue(range({ access_by_source: [] }))
  renderTab({
    prompts: 0,
    artifacts: 0,
    memories: 0,
    blueprints: 0,
    feed_items: 0,
    total: 0,
  })

  expect(
    await screen.findByText('No access recorded in this range.')
  ).toBeInTheDocument()
  expect(
    screen.getByText('This project has no resources yet.')
  ).toBeInTheDocument()
})

it('keeps the other panels when the creation series fails', async () => {
  svc.getCreationMetrics.mockRejectedValue(new Error('creation series down'))
  renderTab()

  expect(await screen.findByText('creation series down')).toBeInTheDocument()
  expect(screen.getByText('Resource access by source')).toBeInTheDocument()
  expect(
    await screen.findByText(/Access events are retained from/)
  ).toBeInTheDocument()
})

it('shows the empty creation series', async () => {
  svc.getCreationMetrics.mockResolvedValue(range({ series: [] }))
  renderTab()

  expect(
    await screen.findByText('Nothing was created in this range.')
  ).toBeInTheDocument()
})

it('shows each range-bound panel loading while its request is in flight', () => {
  const pending = () => new Promise(() => undefined)
  svc.getCreationMetrics.mockReturnValue(pending())
  svc.getAccessMetrics.mockReturnValue(pending())
  const { container } = renderTab()

  // Two chart skeletons; the breakdown needs no request.
  expect(
    container.querySelectorAll('.animate-pulse').length
  ).toBeGreaterThanOrEqual(2)
  expect(
    screen.queryByText(/Access events are retained/)
  ).not.toBeInTheDocument()
  expect(screen.getByText('By type')).toBeInTheDocument()
})

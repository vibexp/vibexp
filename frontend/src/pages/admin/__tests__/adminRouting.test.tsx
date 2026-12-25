/**
 * Routing test for the decoupled `/admin` branch (#456).
 *
 * Mounts the same tree `App.tsx` mounts — `RequireInstanceAdmin` → `AdminShell`
 * → `AdminRoutes` under a `/admin/*` route that is a **sibling** of the app
 * catch-all, with **no** `TeamProvider`/`ProjectProvider`. `useTeam`/`useProject`
 * throw outside their providers, so any page or shell component that reached for
 * team context would fail this render rather than production.
 *
 * `adminService` is mocked so the pages render deterministic content;
 * `teamService`/`projectService` are mocked only to assert they are never called.
 */
import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import type { Mocked } from 'vitest'

import { AlertProvider } from '@/contexts/AlertContext'
import { ThemeProvider } from '@/lib/theme'
import { AdminRoutes } from '@/pages/admin/AdminRoutes'
import { AdminShell } from '@/pages/admin/AdminShell'
import { RequireInstanceAdmin } from '@/pages/admin/RequireInstanceAdmin'
import type {
  AdminDashboardOverview,
  AdminProjectListResponse,
  AdminTeamListResponse,
  AdminUserListResponse,
} from '@/services/adminService'

const mockUseAuth = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/services/adminService', () => ({
  adminService: {
    getDashboardOverview: vi.fn(),
    getDashboardTimeseries: vi.fn(),
    listUsers: vi.fn(),
    listTeams: vi.fn(),
    getUser: vi.fn(),
    getTeam: vi.fn(),
    listProjects: vi.fn(),
    getProject: vi.fn(),
    // The audit log's presets menu loads on mount (#1148).
    getSavedFilters: vi.fn(() => new Promise(() => {})),
    // Settings → Email (#1191) loads its settings and history on mount.
    getInstanceEmailSettings: vi.fn(() => new Promise(() => {})),
    listInstanceEmailSettingsAudit: vi.fn(() => new Promise(() => {})),
  },
}))

// Settings → Search / AI Summary (#1202) and Audit log (#1518) load their settings and history on
// mount; left pending, since routing is all this suite asserts.
vi.mock('@/services/adminSettingsService', () => ({
  adminSettingsService: {
    getSearchSettings: vi.fn(() => new Promise(() => {})),
    listSearchSettingsAudit: vi.fn(() => new Promise(() => {})),
    getAISummarySettings: vi.fn(() => new Promise(() => {})),
    listAISummarySettingsAudit: vi.fn(() => new Promise(() => {})),
    getAuditLogSettings: vi.fn(() => new Promise(() => {})),
    listAuditLogSettingsAudit: vi.fn(() => new Promise(() => {})),
  },
}))

// Settings → Authentication (#1239) loads its providers, allowlist, admins and
// history on mount; left pending for the same reason.
vi.mock('@/services/authSettingsService', () => ({
  authSettingsService: {
    listProviders: vi.fn(() => new Promise(() => {})),
    getAllowlist: vi.fn(() => new Promise(() => {})),
    listAdmins: vi.fn(() => new Promise(() => {})),
    listAudit: vi.fn(() => new Promise(() => {})),
  },
}))

vi.mock('@/services/teamService', () => ({
  teamService: { getTeams: vi.fn() },
}))

vi.mock('@/services/projectService', () => ({
  projectService: { getProjects: vi.fn() },
}))

import { adminService } from '@/services/adminService'
import { projectService } from '@/services/projectService'
import { teamService } from '@/services/teamService'

const mockAdminService = adminService as Mocked<typeof adminService>

const overview: AdminDashboardOverview = {
  counts: {
    users: 42,
    teams: 7,
    projects: 30,
    prompts: 3,
    artifacts: 5,
    memories: 9,
    blueprints: 2,
    agents: 1,
    feeds: 4,
    api_keys: 6,
  },
  breakdowns: [],
  system_health: { database_size_bytes: 1024, tables: [] },
  version: '1.2.3',
}

const emptyUsers: AdminUserListResponse = {
  users: [],
  total_count: 0,
  page: 1,
  per_page: 20,
  total_pages: 0,
}

const emptyTeams: AdminTeamListResponse = {
  teams: [],
  total_count: 0,
  page: 1,
  per_page: 20,
  total_pages: 0,
}

const emptyProjects: AdminProjectListResponse = {
  projects: [],
  total_count: 0,
  page: 1,
  per_page: 20,
  total_pages: 0,
}

function AppShellStub() {
  const { pathname, search } = useLocation()
  return (
    <div>
      app shell
      <span data-testid="app-location">{`${pathname}${search}`}</span>
    </div>
  )
}

/**
 * Mirrors `App.tsx`: `/admin/*` first, then the catch-all standing in for
 * `MainApp`. If the mount point or its `/*` suffix regressed, these paths would
 * render "app shell" instead.
 */
function renderAt(path: string) {
  // AlertProvider sits above the /admin route in App.tsx too; pages that
  // report errors through useErrorHandler (Settings → Email, #1191) need it.
  return render(
    <AlertProvider>
      <ThemeProvider defaultTheme="light">
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route
              path="/admin/*"
              element={
                <RequireInstanceAdmin>
                  <AdminShell>
                    <AdminRoutes />
                  </AdminShell>
                </RequireInstanceAdmin>
              }
            />
            <Route path="/*" element={<AppShellStub />} />
          </Routes>
        </MemoryRouter>
      </ThemeProvider>
    </AlertProvider>
  )
}

function asAdmin() {
  mockUseAuth.mockReturnValue({
    user: { id: 'u1', email: 'admin@example.com', is_instance_admin: true },
    isLoading: false,
    logout: vi.fn(),
  })
}

const adminNav = () =>
  screen.queryByRole('navigation', { name: 'Admin sections' })

beforeEach(() => {
  vi.clearAllMocks()
  mockAdminService.getDashboardOverview.mockResolvedValue(overview)
  mockAdminService.getDashboardTimeseries.mockResolvedValue({
    from: '2026-06-25T00:00:00Z',
    to: '2026-07-25T00:00:00Z',
    granularity: 'day',
    growth: [],
    sign_ins: [],
    access_by_source: [],
    data_window: {
      sign_ins_earliest_retained_at: '2026-04-26T00:00:00Z',
      access_by_source_earliest_retained_at: '2026-04-26T00:00:00Z',
    },
  })
  mockAdminService.listUsers.mockResolvedValue(emptyUsers)
  mockAdminService.listTeams.mockResolvedValue(emptyTeams)
  mockAdminService.listProjects.mockResolvedValue(emptyProjects)
})

it('renders the Dashboard at /admin inside the admin shell', async () => {
  asAdmin()
  renderAt('/admin')

  expect(
    screen.getByRole('heading', { name: 'Dashboard', level: 1 })
  ).toBeInTheDocument()
  expect(adminNav()).toBeInTheDocument()
  // The dashboard loaded: a totals card and the backend version resolved.
  expect(await screen.findByText('42')).toBeInTheDocument()
  expect(screen.getByText(/Backend version 1\.2\.3/)).toBeInTheDocument()
})

it.each([
  ['/admin/audit', 'Audit'],
  ['/admin/settings/site-info', 'Site info'],
  ['/admin/settings/email', 'Email'],
  ['/admin/settings/search', 'Search'],
  ['/admin/settings/ai-summary', 'AI Summary'],
  ['/admin/settings/auth', 'Authentication'],
  ['/admin/settings/audit-log', 'Audit log'],
])('renders %s inside the admin shell', async (path, heading) => {
  asAdmin()
  renderAt(path)

  expect(
    await screen.findByRole('heading', { name: heading, level: 1 })
  ).toBeInTheDocument()
  expect(screen.queryByText(/app shell/)).not.toBeInTheDocument()
  // The shell titles any nav path, so also prove a route renders there.
  expect(screen.queryByText('Page not found')).not.toBeInTheDocument()
})

it.each([
  ['/admin/users', '/organization/members'],
  ['/admin/teams', '/organization/teams'],
  ['/admin/projects', '/organization/projects'],
  // The search means the same there; the other list filters do not.
  [
    '/admin/users?search=ada+l&status=suspended&page=3',
    '/organization/members?search=ada+l',
  ],
  ['/admin/users/u1', '/organization/members/u1'],
  ['/admin/teams/t1?tab=freshness', '/organization/teams/t1?tab=freshness'],
  [
    '/admin/projects/p1?tab=configuration&x=1',
    '/organization/projects/p1?tab=configuration',
  ],
])('sends the old address %s to %s (#1777)', (from, to) => {
  asAdmin()
  renderAt(from)

  expect(screen.getByTestId('app-location')).toHaveTextContent(
    new RegExp(`^${to.replace(/[?+]/g, '\\$&')}$`)
  )
  expect(adminNav()).not.toBeInTheDocument()
})

it('renders an in-shell not-found for an unknown /admin path', () => {
  asAdmin()
  renderAt('/admin/nope')

  expect(
    screen.getByRole('heading', { name: 'Page not found' })
  ).toBeInTheDocument()
  // Still inside the shell rather than bounced to the product 404.
  expect(adminNav()).toBeInTheDocument()
  expect(screen.queryByText(/app shell/)).not.toBeInTheDocument()
})

it('needs no team or project context under /admin', async () => {
  asAdmin()
  renderAt('/admin')

  expect(await screen.findByText('42')).toBeInTheDocument()
  expect(teamService.getTeams).not.toHaveBeenCalled()
  expect(projectService.getProjects).not.toHaveBeenCalled()
})

it('blocks a non-admin entering /admin directly by URL', () => {
  mockUseAuth.mockReturnValue({
    user: { id: 'u1', is_instance_admin: false },
    isLoading: false,
    logout: vi.fn(),
  })
  renderAt('/admin')

  expect(screen.getByText(/app shell/)).toBeInTheDocument()
  expect(adminNav()).not.toBeInTheDocument()
})

it('shows no admin content while the identity is still resolving', () => {
  mockUseAuth.mockReturnValue({
    user: null,
    isLoading: true,
    logout: vi.fn(),
  })
  renderAt('/admin')

  expect(adminNav()).not.toBeInTheDocument()
  expect(mockAdminService.getDashboardOverview).not.toHaveBeenCalled()
})

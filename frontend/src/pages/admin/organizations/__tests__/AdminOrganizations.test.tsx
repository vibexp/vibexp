import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  type AdminOrganization,
  adminOrganizationService,
  type AdminTeamMoveReport,
} from '@/services/adminOrganizationService'

import { AdminOrganizations } from '../AdminOrganizations'

vi.mock('sonner', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

vi.mock('@/services/adminOrganizationService', () => ({
  adminOrganizationService: {
    listOrganizations: vi.fn(),
    createOrganization: vi.fn(),
    updateOrganization: vi.fn(),
    makeDefault: vi.fn(),
    suspendOrganization: vi.fn(),
    reactivateOrganization: vi.fn(),
    scheduleDeletion: vi.fn(),
    cancelDeletion: vi.fn(),
    appointOwner: vi.fn(),
    moveTeam: vi.fn(),
  },
}))

const mockService = vi.mocked(adminOrganizationService)

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

function makeOrg(
  overrides: Partial<AdminOrganization> = {}
): AdminOrganization {
  return {
    id: 'org-default',
    name: 'Default Org',
    slug: 'default',
    status: 'active',
    purge_after: null,
    is_default: true,
    owners: [
      { user_id: 'u-1', email: 'owner@default.test', name: 'Default Owner' },
    ],
    pending_owner_invitations: [],
    usage: {
      members: 12,
      teams: 3,
      projects: 8,
      resources: 150,
      attachment_bytes: 2048,
    },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

const defaultOrg = makeOrg()
const acmeOrg = makeOrg({
  id: 'org-acme',
  name: 'Acme Corp',
  slug: 'acme',
  is_default: false,
  owners: [],
  pending_owner_invitations: [
    {
      email: 'ceo@acme.test',
      expires_at: '2027-01-05T00:00:00Z',
    },
  ],
  usage: {
    members: 0,
    teams: 0,
    projects: 0,
    resources: 0,
    attachment_bytes: 0,
  },
})

function listResponse(organizations: AdminOrganization[]) {
  return {
    organizations,
    total_count: organizations.length,
    page: 1,
    per_page: 20,
    total_pages: 1,
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  mockService.listOrganizations.mockResolvedValue(
    listResponse([defaultOrg, acmeOrg])
  )
})

describe('AdminOrganizations', () => {
  it('lists organizations with usage counts and pending owner invitations without exposing member lists or content', async () => {
    render(<AdminOrganizations />)

    expect(await screen.findByText('Default Org')).toBeInTheDocument()
    expect(screen.getByText('Acme Corp')).toBeInTheDocument()

    const defaultRow = screen.getByTestId('admin-org-row-org-default')
    expect(within(defaultRow).getByText('Default')).toBeInTheDocument()
    expect(within(defaultRow).getByText('12')).toBeInTheDocument()
    expect(within(defaultRow).getByText('150')).toBeInTheDocument()
    expect(within(defaultRow).getByText('Default Owner')).toBeInTheDocument()

    const acmeRow = screen.getByTestId('admin-org-row-org-acme')
    expect(within(acmeRow).getByText('ceo@acme.test')).toBeInTheDocument()
    expect(within(acmeRow).getByText('Pending invitation')).toBeInTheDocument()
  })

  it('counts organizations with the right noun, and says what the page is for before the list loads (#2022)', async () => {
    const { unmount } = render(<AdminOrganizations />)
    expect(
      screen.getByText('Manage organizations on this instance.')
    ).toBeInTheDocument()
    expect(
      await screen.findByText('2 organizations on this instance.')
    ).toBeInTheDocument()
    unmount()

    mockService.listOrganizations.mockResolvedValue(listResponse([defaultOrg]))
    render(<AdminOrganizations />)
    expect(
      await screen.findByText('1 organization on this instance.')
    ).toBeInTheDocument()
  })

  it('creates an organization, shows the invitation link, and refreshes so the pending owner invitation is visible', async () => {
    const user = userEvent.setup()
    const createdOrg = makeOrg({
      id: 'org-new',
      name: 'Beta Labs',
      slug: 'beta-labs',
      is_default: false,
      owners: [],
      pending_owner_invitations: [
        { email: 'founder@beta.test', expires_at: '2027-01-10T00:00:00Z' },
      ],
    })
    mockService.listOrganizations
      .mockResolvedValueOnce(listResponse([defaultOrg]))
      .mockResolvedValueOnce(listResponse([defaultOrg, createdOrg]))

    mockService.createOrganization.mockResolvedValue({
      organization: createdOrg,
      owner_invitation: {
        id: 'inv-1',
        invitee_email: 'founder@beta.test',
        token: 'secret-token-123',
        expires_at: '2027-01-10T00:00:00Z',
      },
    })

    render(<AdminOrganizations />)
    await screen.findByText('Default Org')

    await user.click(
      screen.getByRole('button', { name: /create organization/i })
    )
    const dialog = await screen.findByRole('dialog')

    await user.type(within(dialog).getByLabelText('Name'), 'Beta Labs')
    expect(within(dialog).getByLabelText('Slug')).toHaveValue('beta-labs')
    await user.type(
      within(dialog).getByLabelText('Owner email'),
      'founder@beta.test'
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Create organization' })
    )

    expect(mockService.createOrganization).toHaveBeenCalledWith({
      name: 'Beta Labs',
      slug: 'beta-labs',
      owner_email: 'founder@beta.test',
    })

    const linkInput = await screen.findByTestId<HTMLInputElement>(
      'created-org-invitation-link'
    )
    expect(linkInput.value).toContain('/invitations/accept/secret-token-123')

    await user.click(screen.getByRole('button', { name: 'Done' }))

    const newRow = await screen.findByTestId('admin-org-row-org-new')
    expect(within(newRow).getByText('founder@beta.test')).toBeInTheDocument()
    expect(within(newRow).getByText('Pending invitation')).toBeInTheDocument()
  })

  it('asks for confirmation stating consequences before suspending an organization', async () => {
    const user = userEvent.setup()
    mockService.suspendOrganization.mockResolvedValue({
      ...acmeOrg,
      status: 'suspended',
    })

    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /suspend/i }))

    const alertDialog = await screen.findByRole('alertdialog')
    expect(alertDialog).toHaveTextContent(/Suspend "Acme Corp"\?/)
    expect(alertDialog).toHaveTextContent(/API keys, MCP connections/i)
    expect(mockService.suspendOrganization).not.toHaveBeenCalled()

    await user.click(
      within(alertDialog).getByRole('button', { name: 'Suspend organization' })
    )

    await waitFor(() => {
      expect(mockService.suspendOrganization).toHaveBeenCalledWith('org-acme')
    })
    const acmeRow = screen.getByTestId('admin-org-row-org-acme')
    expect(within(acmeRow).getByText('Suspended')).toBeInTheDocument()
  })

  it('asks for confirmation with 30-day notice before scheduling deletion, and supports cancelling it', async () => {
    const user = userEvent.setup()
    const suspendedAcme = makeOrg({
      ...acmeOrg,
      status: 'suspended',
      purge_after: null,
    })
    mockService.listOrganizations.mockResolvedValue(
      listResponse([defaultOrg, suspendedAcme])
    )
    mockService.scheduleDeletion.mockResolvedValue({
      ...suspendedAcme,
      purge_after: '2027-01-25T00:00:00Z',
    })
    mockService.cancelDeletion.mockResolvedValue({
      ...suspendedAcme,
      purge_after: null,
    })

    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    // Schedule deletion
    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: /schedule deletion/i })
    )

    const deleteDialog = await screen.findByRole('alertdialog')
    expect(deleteDialog).toHaveTextContent(/30 days/i)
    expect(deleteDialog).toHaveTextContent(/User accounts are not deleted/i)
    expect(mockService.scheduleDeletion).not.toHaveBeenCalled()

    await user.click(
      within(deleteDialog).getByRole('button', { name: 'Schedule deletion' })
    )

    await waitFor(() => {
      expect(mockService.scheduleDeletion).toHaveBeenCalledWith('org-acme')
    })
    expect(
      await screen.findByTestId('org-purge-after-org-acme')
    ).toBeInTheDocument()

    // Cancel deletion
    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: /cancel deletion/i })
    )
    const cancelDialog = await screen.findByRole('alertdialog')
    await user.click(
      within(cancelDialog).getByRole('button', { name: 'Cancel deletion' })
    )
    await waitFor(() => {
      expect(mockService.cancelDeletion).toHaveBeenCalledWith('org-acme')
    })
  })

  it('does not offer suspend or delete on the default organization', async () => {
    const user = userEvent.setup()
    render(<AdminOrganizations />)
    await screen.findByText('Default Org')

    await user.click(
      screen.getByRole('button', { name: 'Actions for Default Org' })
    )
    expect(
      await screen.findByRole('menuitem', { name: /^edit$/i })
    ).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: /make default/i })).toBeNull()
    expect(screen.queryByRole('menuitem', { name: /suspend/i })).toBeNull()
    expect(
      screen.queryByRole('menuitem', { name: /schedule deletion/i })
    ).toBeNull()
  })

  it('edits an organization and appoints an owner', async () => {
    const user = userEvent.setup()
    mockService.updateOrganization.mockResolvedValue({
      ...acmeOrg,
      name: 'Acme Renamed',
    })
    mockService.appointOwner.mockResolvedValue({
      organization: {
        ...acmeOrg,
        name: 'Acme Renamed',
        pending_owner_invitations: [
          { email: 'new-owner@acme.test', expires_at: '2027-01-12T00:00:00Z' },
        ],
      },
      owner_invitation: {
        id: 'inv-2',
        invitee_email: 'new-owner@acme.test',
        token: 'owner-token-456',
        expires_at: '2027-01-12T00:00:00Z',
      },
    })

    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    // Rename
    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /^edit$/i }))
    const editDialog = await screen.findByRole('dialog')
    const nameInput = within(editDialog).getByLabelText('Name')
    await user.clear(nameInput)
    await user.type(nameInput, 'Acme Renamed')
    await user.click(within(editDialog).getByRole('button', { name: 'Save' }))

    expect(mockService.updateOrganization).toHaveBeenCalledWith('org-acme', {
      name: 'Acme Renamed',
    })
    expect(await screen.findByText('Acme Renamed')).toBeInTheDocument()

    // Appoint owner
    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Renamed' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: /appoint owner/i })
    )
    const appointDialog = await screen.findByRole('dialog')
    await user.type(
      within(appointDialog).getByLabelText('Email address'),
      'new-owner@acme.test'
    )
    await user.click(
      within(appointDialog).getByRole('button', { name: 'Appoint owner' })
    )

    expect(mockService.appointOwner).toHaveBeenCalledWith('org-acme', {
      email: 'new-owner@acme.test',
      demote_current_owners: false,
    })
    const appointedLink = await screen.findByTestId<HTMLInputElement>(
      'appointed-owner-invitation-link'
    )
    expect(appointedLink.value).toContain('/invitations/accept/owner-token-456')
  })

  it('offers Make default only on active, non-default organizations', async () => {
    const user = userEvent.setup()
    const suspendedOrg = makeOrg({
      id: 'org-suspended',
      name: 'Suspended Org',
      slug: 'suspended',
      status: 'suspended',
      is_default: false,
    })
    mockService.listOrganizations.mockResolvedValue(
      listResponse([defaultOrg, acmeOrg, suspendedOrg])
    )
    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    expect(
      await screen.findByRole('menuitem', { name: /make default/i })
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')

    await user.click(
      screen.getByRole('button', { name: 'Actions for Suspended Org' })
    )
    expect(
      await screen.findByRole('menuitem', { name: /^edit$/i })
    ).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: /make default/i })).toBeNull()
  })

  it('makes another organization the default, refreshes the list, and moves suspend/delete to the former default', async () => {
    const user = userEvent.setup()
    const newDefault = { ...acmeOrg, is_default: true }
    const formerDefault = { ...defaultOrg, is_default: false }
    mockService.makeDefault.mockResolvedValue(newDefault)
    mockService.listOrganizations
      .mockResolvedValueOnce(listResponse([defaultOrg, acmeOrg]))
      .mockResolvedValue(listResponse([newDefault, formerDefault]))

    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: /make default/i })
    )
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText(/only the default flag moves/i)
    ).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole('button', { name: 'Make default' })
    )

    expect(mockService.makeDefault).toHaveBeenCalledWith('org-acme')
    await waitFor(() => {
      expect(mockService.listOrganizations).toHaveBeenCalledTimes(2)
    })
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
    })

    const rows = screen.getAllByTestId(/^admin-org-row-/)
    expect(rows[0]).toHaveAttribute('data-testid', 'admin-org-row-org-acme')
    expect(within(rows[0]).getByText('Default')).toBeInTheDocument()
    expect(within(rows[1]).queryByText('Default')).toBeNull()

    // The new default can no longer be suspended…
    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await screen.findByRole('menuitem', { name: /^edit$/i })
    expect(screen.queryByRole('menuitem', { name: /suspend/i })).toBeNull()
    expect(screen.queryByRole('menuitem', { name: /make default/i })).toBeNull()
    await user.keyboard('{Escape}')

    // …and the former default can.
    await user.click(
      screen.getByRole('button', { name: 'Actions for Default Org' })
    )
    expect(
      await screen.findByRole('menuitem', { name: /suspend/i })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('menuitem', { name: /make default/i })
    ).toBeInTheDocument()
  })

  it('requires a dry run before allowing a team move to be confirmed', async () => {
    const user = userEvent.setup()
    const dryRunReport: AdminTeamMoveReport = {
      dry_run: true,
      team_id: '11111111-1111-1111-1111-111111111111',
      team_name: 'Platform',
      team_slug: 'platform',
      organization_id: 'org-acme',
      owner_user_id: 'u-1',
      owner_changed: false,
      members: [
        {
          user_id: 'u-1',
          email: 'owner@default.test',
          name: 'Default Owner',
          role: 'owner',
        },
      ],
      members_losing_access: [
        {
          user_id: 'u-2',
          email: 'bob@default.test',
          name: 'Bob',
          role: 'member',
        },
      ],
      copied_statuses: [],
      copied_types: [],
      inactive_settings: ['search'],
      ai_summary_provider_cleared: true,
      invitations_changed: 1,
      members_needing_new_credentials: 1,
      search: 're_embedding',
    }
    mockService.moveTeam
      .mockResolvedValueOnce(dryRunReport)
      .mockResolvedValueOnce({ ...dryRunReport, dry_run: false })

    render(<AdminOrganizations />)
    await screen.findByText('Default Org')

    await user.click(screen.getByRole('button', { name: /move team/i }))
    const dialog = await screen.findByRole('dialog')

    // Confirm button is NOT shown before dry run
    expect(
      within(dialog).queryByRole('button', { name: 'Confirm move' })
    ).toBeNull()

    // Select destination org
    await user.click(within(dialog).getByLabelText('Destination organization'))
    await user.click(await screen.findByRole('option', { name: /Acme Corp/i }))

    // Enter team ID
    await user.type(
      within(dialog).getByLabelText('Team ID'),
      '11111111-1111-1111-1111-111111111111'
    )

    // Run dry run
    await user.click(
      within(dialog).getByRole('button', { name: /preview move/i })
    )

    expect(mockService.moveTeam).toHaveBeenCalledWith(
      'org-default',
      '11111111-1111-1111-1111-111111111111',
      {
        destination_organization_id: 'org-acme',
        dry_run: true,
      }
    )

    const report = await within(dialog).findByTestId('move-team-dry-run-report')
    expect(report).toHaveTextContent('Platform')
    expect(report).toHaveTextContent(/1 member will lose access/i)
    expect(report).toHaveTextContent(/Re-embedding required/i)

    // Now Confirm move is available
    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm move' })
    )

    await waitFor(() => {
      expect(mockService.moveTeam).toHaveBeenLastCalledWith(
        'org-default',
        '11111111-1111-1111-1111-111111111111',
        {
          destination_organization_id: 'org-acme',
          dry_run: false,
        }
      )
    })
  })

  it('reactivates a suspended organization and surfaces load errors', async () => {
    const user = userEvent.setup()
    const suspendedAcme = makeOrg({
      ...acmeOrg,
      status: 'suspended',
      purge_after: null,
    })
    mockService.listOrganizations.mockResolvedValueOnce(
      listResponse([defaultOrg, suspendedAcme])
    )
    mockService.reactivateOrganization.mockResolvedValue({
      ...suspendedAcme,
      status: 'active',
    })

    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: /reactivate/i })
    )
    const alertDialog = await screen.findByRole('alertdialog')
    await user.click(
      within(alertDialog).getByRole('button', {
        name: 'Reactivate organization',
      })
    )

    await waitFor(() => {
      expect(mockService.reactivateOrganization).toHaveBeenCalledWith(
        'org-acme'
      )
    })
    const acmeRow = screen.getByTestId('admin-org-row-org-acme')
    expect(within(acmeRow).getByText('Active')).toBeInTheDocument()
  })

  it('handles pagination and loads all pages in MoveTeamDialog when total_pages > 1', async () => {
    const user = userEvent.setup()
    const gammaOrg = makeOrg({
      id: 'org-gamma',
      name: 'Gamma Inc',
      slug: 'gamma',
      is_default: false,
      owners: [],
      pending_owner_invitations: [],
    })
    mockService.listOrganizations
      .mockResolvedValueOnce({
        organizations: [defaultOrg],
        total_count: 2,
        page: 1,
        per_page: 20,
        total_pages: 2,
      })
      .mockResolvedValueOnce({
        organizations: [gammaOrg],
        total_count: 2,
        page: 2,
        per_page: 20,
        total_pages: 2,
      })
      // MoveTeamDialog fetches all pages with limit 100
      .mockResolvedValueOnce({
        organizations: [defaultOrg, gammaOrg],
        total_count: 2,
        page: 1,
        per_page: 100,
        total_pages: 1,
      })

    render(<AdminOrganizations />)
    await screen.findByText('Default Org')
    expect(screen.getByText('Page 1 of 2')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Next' }))
    await screen.findByText('Gamma Inc')

    await user.click(screen.getByRole('button', { name: /move team/i }))
    const dialog = await screen.findByRole('dialog')

    await waitFor(() => {
      expect(mockService.listOrganizations).toHaveBeenCalledWith({
        page: 1,
        limit: 100,
      })
    })

    // Enter optional slug and owner, and verify dry run failure shows error
    mockService.moveTeam.mockRejectedValueOnce(new Error('slug taken'))
    await user.click(within(dialog).getByLabelText('Destination organization'))
    await user.click(await screen.findByRole('option', { name: /Gamma Inc/i }))
    await user.type(
      within(dialog).getByLabelText('Team ID'),
      '22222222-2222-2222-2222-222222222222'
    )
    await user.type(within(dialog).getByLabelText(/New slug/i), 'platform-2')
    await user.type(
      within(dialog).getByLabelText(/New owner user ID/i),
      '33333333-3333-3333-3333-333333333333'
    )
    await user.click(
      within(dialog).getByRole('button', { name: /preview move/i })
    )

    expect(await within(dialog).findByText('slug taken')).toBeInTheDocument()
    expect(mockService.moveTeam).toHaveBeenCalledWith(
      'org-default',
      '22222222-2222-2222-2222-222222222222',
      {
        destination_organization_id: 'org-gamma',
        dry_run: true,
        slug: 'platform-2',
        owner_user_id: '33333333-3333-3333-3333-333333333333',
      }
    )
  })

  it('validates invalid slugs on create and handles direct owner appointment with demotion', async () => {
    const user = userEvent.setup()
    mockService.appointOwner.mockResolvedValue({
      organization: {
        ...acmeOrg,
        owners: [{ user_id: 'u-9', email: 'member@acme.test', name: 'Member' }],
      },
    })

    render(<AdminOrganizations />)
    await screen.findByText('Acme Corp')

    // Invalid slug on Create
    await user.click(
      screen.getByRole('button', { name: /create organization/i })
    )
    const createDialog = await screen.findByRole('dialog')
    await user.type(within(createDialog).getByLabelText('Name'), 'Bad Org')
    const slugInput = within(createDialog).getByLabelText('Slug')
    await user.clear(slugInput)
    await user.type(slugInput, 'BAD_SLUG!')
    await user.type(
      within(createDialog).getByLabelText('Owner email'),
      'a@b.test'
    )
    await user.click(
      within(createDialog).getByRole('button', { name: 'Create organization' })
    )
    expect(
      await within(createDialog).findByText(
        /Slug must contain lowercase letters, digits/i
      )
    ).toBeInTheDocument()
    expect(mockService.createOrganization).not.toHaveBeenCalled()
    await user.click(
      within(createDialog).getByRole('button', { name: 'Cancel' })
    )

    // Direct owner appointment with demote_current_owners
    await user.click(
      screen.getByRole('button', { name: 'Actions for Acme Corp' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: /appoint owner/i })
    )
    const appointDialog = await screen.findByRole('dialog')
    await user.type(
      within(appointDialog).getByLabelText('Email address'),
      'member@acme.test'
    )
    await user.click(
      within(appointDialog).getByLabelText(/demote current owners/i)
    )
    await user.click(
      within(appointDialog).getByRole('button', { name: 'Appoint owner' })
    )

    await waitFor(() => {
      expect(mockService.appointOwner).toHaveBeenCalledWith('org-acme', {
        email: 'member@acme.test',
        demote_current_owners: true,
      })
    })
  })
})

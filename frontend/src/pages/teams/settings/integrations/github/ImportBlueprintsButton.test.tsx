import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { toast } from '@/lib/toast'
import type {
  BlueprintImportReport,
  GitHubRepository,
} from '@/services/githubIntegrationService'
import { githubIntegrationService } from '@/services/githubIntegrationService'

import { ImportBlueprintsButton } from './ImportBlueprintsButton'

const handleError = vi.hoisted(() => vi.fn())

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ currentTeam: { id: 'team-1' } }),
}))
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock('@/services/githubIntegrationService', () => ({
  githubIntegrationService: { importBlueprints: vi.fn() },
}))

const importBlueprints = vi.mocked(githubIntegrationService.importBlueprints)

const repository: GitHubRepository = {
  id: 42,
  name: 'api',
  full_name: 'acme/api',
  private: false,
  html_url: 'https://github.com/acme/api',
  description: null,
  owner: { login: 'acme', type: 'Organization' },
}

const emptyReport: BlueprintImportReport = {
  total_scanned: 0,
  total_successful: 0,
  total_failed: 0,
  total_skipped: 0,
  successful_items: [],
  failed_items: [],
  skipped_items: [],
  total_updated: 0,
  total_conflicts: 0,
  total_up_to_date: 0,
  updated_items: [],
  conflict_items: [],
  up_to_date_items: [],
  total_companions_imported: 0,
  total_companions_removed: 0,
  total_companions_skipped: 0,
  companion_items: [],
}

const conflictReport: BlueprintImportReport = {
  ...emptyReport,
  total_conflicts: 3,
  conflict_items: [
    {
      file_path: 'CLAUDE.md',
      blueprint_id: 'bp-claude',
      cause: 'other_repository',
      source_repository: 'https://github.com/acme/web',
      reason: 'From another repository',
    },
    {
      file_path: 'AGENTS.md',
      blueprint_id: 'bp-agents',
      cause: 'other_repository',
      source_repository: 'https://github.com/acme/docs',
      reason: 'From another repository',
    },
    {
      file_path: 'CURSOR.md',
      blueprint_id: 'bp-cursor',
      cause: 'edited',
      reason: 'Edited in VibeXP',
    },
  ],
}

async function importWithConflicts() {
  importBlueprints.mockResolvedValueOnce(conflictReport)
  render(<ImportBlueprintsButton repository={repository} />)
  await userEvent.click(
    screen.getByRole('button', { name: 'Import Blueprints' })
  )
  await userEvent.click(screen.getByRole('button', { name: 'Yes, Import' }))
  await screen.findByRole('tab', { name: 'Unchanged (3)' })
}

async function confirmReplacing(checkbox: string, selectedCount: number) {
  await userEvent.click(screen.getByRole('checkbox', { name: checkbox }))
  await userEvent.click(
    screen.getByRole('button', {
      name: `Replace selected (${String(selectedCount)})`,
    })
  )
  return screen.findByRole('alertdialog')
}

const confirmReplacingClaude = () => confirmReplacing('Replace CLAUDE.md', 1)

describe('ImportBlueprintsButton', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('offers to replace only blueprints from another repository', async () => {
    await importWithConflicts()

    expect(
      screen.getAllByRole('checkbox').map(box => box.getAttribute('aria-label'))
    ).toEqual(['Replace CLAUDE.md', 'Replace AGENTS.md'])
    expect(screen.getByText('Edited in VibeXP')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Replace selected (0)' })
    ).toBeDisabled()
  })

  it('names the source repository and the version history before replacing', async () => {
    await importWithConflicts()
    const dialog = await confirmReplacingClaude()

    expect(dialog).toHaveTextContent('CLAUDE.md')
    expect(dialog).toHaveTextContent(
      'Currently from https://github.com/acme/web'
    )
    expect(dialog).toHaveTextContent('New content comes from acme/api')
    expect(dialog).not.toHaveTextContent('AGENTS.md')
    expect(dialog).toHaveTextContent('stays in the version history')

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Cancel' })
    )
    expect(importBlueprints).toHaveBeenCalledTimes(1)
  })

  it('replaces the selected blueprints and shows the new report', async () => {
    await importWithConflicts()
    const dialog = await confirmReplacingClaude()
    importBlueprints.mockResolvedValueOnce({
      ...conflictReport,
      total_updated: 1,
      updated_items: [
        {
          file_path: 'CLAUDE.md',
          blueprint_id: 'bp-claude',
          title: 'Claude rules',
          type: 'general',
        },
      ],
      total_conflicts: 2,
      conflict_items: conflictReport.conflict_items.slice(1),
    })

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Replace' })
    )

    expect(await screen.findByText('Claude rules')).toBeInTheDocument()
    expect(importBlueprints).toHaveBeenLastCalledWith('team-1', 42, [
      'bp-claude',
    ])
    expect(toast.success).toHaveBeenLastCalledWith(
      'Successfully updated 1 blueprint from api'
    )
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })
    await userEvent.click(screen.getByRole('tab', { name: 'Unchanged (2)' }))
    expect(
      screen.getByRole('button', { name: 'Replace selected (0)' })
    ).toBeDisabled()
  })

  it('does not report a failed replacement as a success', async () => {
    await importWithConflicts()
    const dialog = await confirmReplacingClaude()
    importBlueprints.mockResolvedValueOnce({
      ...emptyReport,
      total_failed: 1,
      failed_items: [{ file_path: 'CLAUDE.md', error: 'failed to import' }],
    })

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Replace' })
    )

    expect(await screen.findByText('failed to import')).toBeInTheDocument()
    expect(toast.success).toHaveBeenCalledTimes(1) // the first import only
    expect(toast.warning).toHaveBeenCalledWith(
      'Scan completed. No blueprints were imported or updated.',
      { description: '1 file failed.' }
    )
  })

  it('shows which chosen blueprint was refused, next to a replaced one', async () => {
    await importWithConflicts()
    await userEvent.click(
      screen.getByRole('checkbox', { name: 'Replace AGENTS.md' })
    )
    const dialog = await confirmReplacing('Replace CLAUDE.md', 2)
    importBlueprints.mockResolvedValueOnce({
      ...emptyReport,
      total_updated: 1,
      updated_items: [
        {
          file_path: 'CLAUDE.md',
          blueprint_id: 'bp-claude',
          title: 'Claude rules',
          type: 'general',
        },
      ],
      total_conflicts: 1,
      conflict_items: [
        { ...conflictReport.conflict_items[1], reason: 'It is locked' },
      ],
    })

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Replace' })
    )

    expect(await screen.findByText('It is locked')).toBeInTheDocument()
    expect(toast.warning).toHaveBeenCalledWith(
      'Successfully updated 1 blueprint from api',
      { description: '1 blueprint could not be replaced.' }
    )
  })

  it('keeps the selection when another tab is opened', async () => {
    await importWithConflicts()
    await userEvent.click(
      screen.getByRole('checkbox', { name: 'Replace CLAUDE.md' })
    )
    await userEvent.click(screen.getByRole('tab', { name: 'Failed (0)' }))
    await userEvent.click(screen.getByRole('tab', { name: 'Unchanged (3)' }))

    expect(
      screen.getByRole('checkbox', { name: 'Replace CLAUDE.md' })
    ).toBeChecked()
  })

  it('cannot be closed or confirmed twice while replacing', async () => {
    await importWithConflicts()
    const dialog = await confirmReplacingClaude()
    let finish: (report: BlueprintImportReport) => void = () => undefined
    importBlueprints.mockReturnValueOnce(
      new Promise(resolve => {
        finish = resolve
      })
    )

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Replace' })
    )
    expect(
      within(dialog).getByRole('button', { name: 'Working…' })
    ).toBeDisabled()
    await userEvent.keyboard('{Escape}')
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    expect(importBlueprints).toHaveBeenCalledTimes(2)

    finish(emptyReport)
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })
  })

  it('keeps the report open when replacing fails', async () => {
    await importWithConflicts()
    const dialog = await confirmReplacingClaude()
    importBlueprints.mockRejectedValueOnce(new Error('offline'))

    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Replace' })
    )

    await waitFor(() => {
      expect(handleError).toHaveBeenCalled()
    })
    expect(
      await screen.findByRole('checkbox', { name: 'Replace CLAUDE.md' })
    ).toBeChecked()
  })

  it('says what a first import did', async () => {
    importBlueprints.mockResolvedValueOnce({
      ...emptyReport,
      total_successful: 2,
      total_updated: 1,
    })
    render(<ImportBlueprintsButton repository={repository} />)
    await userEvent.click(
      screen.getByRole('button', { name: 'Import Blueprints' })
    )
    await userEvent.click(screen.getByRole('button', { name: 'Yes, Import' }))

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        'Successfully imported 2 blueprints and updated 1 blueprint from api'
      )
    })
    expect(importBlueprints).toHaveBeenCalledWith('team-1', 42, [])
  })
})

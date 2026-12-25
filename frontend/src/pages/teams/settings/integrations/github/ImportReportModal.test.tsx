import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import type { BlueprintImportReport } from '@/services/githubIntegrationService'

import { ImportReportModal } from './ImportReportModal'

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

const imported = {
  file_path: 'AGENTS.md',
  blueprint_id: 'bp-new',
  title: 'Agents',
  type: 'general',
}

const leftAlone = {
  file_path: 'CLAUDE.md',
  blueprint_id: 'bp-other',
  cause: 'other_repository' as const,
  source_repository: 'https://github.com/o/other',
  reason: 'A blueprint imported from https://github.com/o/other is in the way',
}

function renderReport(report: Partial<BlueprintImportReport>) {
  render(
    <ImportReportModal
      isOpen
      report={{ ...emptyReport, ...report }}
      repositoryName="api"
      onClose={vi.fn()}
      onReplace={vi.fn()}
      isReplacing={false}
    />
  )
}

describe('ImportReportModal', () => {
  it('opens on the blueprints left unchanged when nothing was imported', () => {
    renderReport({ total_conflicts: 1, conflict_items: [leftAlone] })

    expect(screen.getByRole('tab', { name: 'Unchanged (1)' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByText('CLAUDE.md')).toBeInTheDocument()
    expect(screen.getByText(leftAlone.reason)).toBeInTheDocument()
  })

  it('opens on the imported blueprints and offers the unchanged ones', async () => {
    renderReport({
      total_successful: 1,
      successful_items: [imported],
      total_conflicts: 1,
      conflict_items: [leftAlone],
    })

    expect(screen.getByText('Agents')).toBeInTheDocument()
    expect(screen.queryByText(leftAlone.reason)).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('tab', { name: 'Unchanged (1)' }))
    expect(screen.getByText(leftAlone.reason)).toBeInTheDocument()
  })

  it('counts and marks updated blueprints as success', () => {
    renderReport({
      total_successful: 1,
      successful_items: [imported],
      total_updated: 1,
      updated_items: [{ ...imported, blueprint_id: 'bp-2', title: 'Rules' }],
      total_conflicts: 1,
      conflict_items: [leftAlone],
    })

    expect(screen.getByRole('tab', { name: 'Success (2)' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByText('Rules')).toBeInTheDocument()
    expect(screen.getAllByText('Updated')).toHaveLength(1)
  })

  it('lists failed and skipped files with their messages', async () => {
    renderReport({
      total_failed: 1,
      failed_items: [{ file_path: 'a.md', error: 'failed to import' }],
      total_skipped: 1,
      skipped_items: [{ file_path: 'b.py', reason: 'Not a markdown file' }],
    })

    await userEvent.click(screen.getByRole('tab', { name: 'Failed (1)' }))
    expect(screen.getByText('failed to import')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('tab', { name: 'Skipped (1)' }))
    expect(screen.getByText('Not a markdown file')).toBeInTheDocument()
  })
})

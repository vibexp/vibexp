import { useState } from 'react'

import { Button } from '@/components/ui/button'
import { useTeam } from '@/contexts/TeamContext'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import type {
  BlueprintImportReport,
  GitHubRepository,
} from '@/services/githubIntegrationService'
import { githubIntegrationService } from '@/services/githubIntegrationService'

import { ImportBlueprintsModal } from './ImportBlueprintsModal'
import { ImportReportModal } from './ImportReportModal'

function countBlueprints(count: number): string {
  return `${String(count)} blueprint${count === 1 ? '' : 's'}`
}

function showImportToast(
  report: BlueprintImportReport,
  repositoryName: string,
  refusedCount: number
) {
  const done = [
    report.total_successful > 0 &&
      `imported ${countBlueprints(report.total_successful)}`,
    report.total_updated > 0 &&
      `updated ${countBlueprints(report.total_updated)}`,
  ].filter(part => part !== false)
  const summary =
    done.length > 0
      ? `Successfully ${done.join(' and ')} from ${repositoryName}`
      : 'Scan completed. No blueprints were imported or updated.'

  const problems = [
    report.total_failed > 0 &&
      `${String(report.total_failed)} ${report.total_failed === 1 ? 'file' : 'files'} failed.`,
    refusedCount > 0 &&
      `${countBlueprints(refusedCount)} could not be replaced.`,
  ].filter(part => part !== false)
  if (problems.length > 0) {
    toast.warning(summary, { description: problems.join(' ') })
  } else {
    toast.success(summary)
  }
}

interface ImportBlueprintsButtonProps {
  repository: GitHubRepository
}

export function ImportBlueprintsButton({
  repository,
}: Readonly<ImportBlueprintsButtonProps>) {
  const { currentTeam } = useTeam()
  const { handleError } = useErrorHandler()
  const [isLoading, setIsLoading] = useState(false)
  const [showConfirmModal, setShowConfirmModal] = useState(false)
  const [showReportModal, setShowReportModal] = useState(false)
  const [importReport, setImportReport] =
    useState<BlueprintImportReport | null>(null)
  const [hasRefused, setHasRefused] = useState(false)
  const [hasImported, setHasImported] = useState(false)

  const handleImport = async (replaceBlueprintIds: string[] = []) => {
    if (!currentTeam) return

    try {
      setIsLoading(true)
      const report = await githubIntegrationService.importBlueprints(
        currentTeam.id,
        repository.id,
        replaceBlueprintIds
      )

      const refused = report.conflict_items
        .map(item => item.blueprint_id)
        .filter(id => replaceBlueprintIds.includes(id))
      setImportReport(report)
      setHasRefused(refused.length > 0)
      setShowConfirmModal(false)

      if (report.total_successful > 0) {
        setHasImported(true)
      }
      showImportToast(report, repository.name, refused.length)

      setShowReportModal(true)
    } catch (error) {
      handleError(error, 'Failed to import blueprints')
    } finally {
      setIsLoading(false)
    }
  }

  return (
    <>
      <Button
        size="sm"
        variant={hasImported ? 'secondary' : 'default'}
        onClick={() => {
          setShowConfirmModal(true)
        }}
        disabled={isLoading}
      >
        {hasImported ? 'Blueprints Imported' : 'Import Blueprints'}
      </Button>

      <ImportBlueprintsModal
        isOpen={showConfirmModal}
        repository={repository}
        onClose={() => {
          setShowConfirmModal(false)
        }}
        onConfirm={() => {
          void handleImport()
        }}
        isLoading={isLoading}
      />

      <ImportReportModal
        isOpen={showReportModal}
        report={importReport}
        repositoryName={repository.full_name}
        hasRefusedReplacements={hasRefused}
        onClose={() => {
          setShowReportModal(false)
        }}
        onReplace={handleImport}
        isReplacing={isLoading}
      />
    </>
  )
}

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

function importSummary(
  report: BlueprintImportReport,
  repositoryName: string
): string {
  const parts = [
    report.total_successful > 0 &&
      `imported ${countBlueprints(report.total_successful)}`,
    report.total_updated > 0 &&
      `updated ${countBlueprints(report.total_updated)}`,
  ].filter(part => part !== false)
  return parts.length > 0
    ? `Successfully ${parts.join(' and ')} from ${repositoryName}`
    : 'Scan completed. No blueprints were imported or updated.'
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

      setImportReport(report)
      setShowConfirmModal(false)

      if (report.total_successful > 0) {
        setHasImported(true)
      }
      toast.success(importSummary(report, repository.name))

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
        repositoryName={repository.name}
        onClose={() => {
          setShowReportModal(false)
        }}
        onReplace={handleImport}
        isReplacing={isLoading}
      />
    </>
  )
}

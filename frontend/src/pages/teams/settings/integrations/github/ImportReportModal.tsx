import { AlertCircle, CheckCircle, XCircle } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type { BlueprintImportReport } from '@/services/githubIntegrationService'

import { FileMessageList } from './FileMessageList'
import { UnchangedBlueprints } from './UnchangedBlueprints'

interface ImportReportModalProps {
  isOpen: boolean
  report: BlueprintImportReport | null
  repositoryName: string
  onClose: () => void
  onReplace: (blueprintIds: string[]) => Promise<void>
  isReplacing: boolean
  /** Some of the chosen blueprints were not replaced, e.g. because of a lock. */
  hasRefusedReplacements?: boolean
}

type TabType = 'success' | 'unchanged' | 'failed' | 'skipped'

/** The tab that shows what needs attention, else what was written. */
function firstTab(
  report: BlueprintImportReport | null,
  hasRefusedReplacements: boolean
): TabType {
  if (!report) return 'success'
  const written = report.total_successful + report.total_updated
  if (written === 0 && report.total_failed > 0) return 'failed'
  if (hasRefusedReplacements) return 'unchanged'
  return written === 0 && report.total_conflicts > 0 ? 'unchanged' : 'success'
}

export function ImportReportModal({
  isOpen,
  report,
  repositoryName,
  onClose,
  onReplace,
  isReplacing,
  hasRefusedReplacements = false,
}: Readonly<ImportReportModalProps>) {
  const [activeTab, setActiveTab] = useState<TabType>(
    firstTab(report, hasRefusedReplacements)
  )

  const [selectedIds, setSelectedIds] = useState<string[]>([])

  useEffect(() => {
    if (isOpen) {
      setSelectedIds([])
      setActiveTab(firstTab(report, hasRefusedReplacements))
    }
  }, [isOpen, report, hasRefusedReplacements])

  if (!report) return null

  const writtenItems = [
    ...report.successful_items.map(item => ({ ...item, isUpdate: false })),
    ...report.updated_items.map(item => ({ ...item, isUpdate: true })),
  ]

  return (
    <Dialog
      open={isOpen}
      onOpenChange={open => {
        if (!open && !isReplacing) onClose()
      }}
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Blueprint Import Report</DialogTitle>
        </DialogHeader>

        <div className="bg-muted rounded-md p-3">
          <h3 className="mb-2 text-sm font-medium">
            Import Summary for {repositoryName}
          </h3>
          <div className="grid grid-cols-2 gap-2 text-sm">
            <div>
              <span className="text-muted-foreground">Total scanned:</span>{' '}
              <span className="font-medium">{report.total_scanned} files</span>
            </div>
            <div>
              <span className="text-muted-foreground">Successful:</span>{' '}
              <span className="font-medium text-success">
                {report.total_successful} blueprints
              </span>
            </div>
            <div>
              <span className="text-muted-foreground">Updated:</span>{' '}
              <span className="font-medium text-success">
                {report.total_updated} blueprints
              </span>
            </div>
            <div>
              <span className="text-muted-foreground">Left unchanged:</span>{' '}
              <span className="font-medium text-warning">
                {report.total_conflicts} blueprints
              </span>
            </div>
            <div>
              <span className="text-muted-foreground">Failed:</span>{' '}
              <span className="font-medium text-destructive">
                {report.total_failed} errors
              </span>
            </div>
            <div>
              <span className="text-muted-foreground">Skipped:</span>{' '}
              <span className="font-medium text-warning">
                {report.total_skipped} files
              </span>
            </div>
          </div>
        </div>

        <Tabs
          value={activeTab}
          onValueChange={value => {
            setActiveTab(value as TabType)
          }}
        >
          <TabsList className="grid w-full grid-cols-4">
            <TabsTrigger value="success">
              Success ({report.total_successful + report.total_updated})
            </TabsTrigger>
            <TabsTrigger value="unchanged">
              Unchanged ({report.total_conflicts})
            </TabsTrigger>
            <TabsTrigger value="failed">
              Failed ({report.total_failed})
            </TabsTrigger>
            <TabsTrigger value="skipped">
              Skipped ({report.total_skipped})
            </TabsTrigger>
          </TabsList>

          <TabsContent value="success">
            <ScrollArea className="h-72">
              {writtenItems.length === 0 ? (
                <p className="text-muted-foreground py-4 text-center text-sm">
                  No blueprints were imported or updated
                </p>
              ) : (
                <div className="space-y-2">
                  {writtenItems.map(item => (
                    <div
                      key={item.blueprint_id}
                      className="rounded-md border border-success/20 bg-success/5 p-3"
                    >
                      <div className="flex items-start gap-3">
                        <CheckCircle className="mt-0.5 size-5 shrink-0 text-success" />
                        <div className="flex-1">
                          <p className="text-sm font-medium">{item.title}</p>
                          <p className="text-muted-foreground mt-0.5 text-xs">
                            {item.file_path}
                          </p>
                          <div className="mt-2 flex items-center gap-2">
                            {item.isUpdate && (
                              <Badge variant="outline">Updated</Badge>
                            )}
                            <Badge variant="secondary">{item.type}</Badge>
                            {item.subtype && (
                              <Badge variant="secondary">{item.subtype}</Badge>
                            )}
                          </div>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </ScrollArea>
          </TabsContent>

          <TabsContent value="unchanged">
            <UnchangedBlueprints
              conflicts={report.conflict_items}
              selectedIds={selectedIds}
              onSelectedIdsChange={setSelectedIds}
              repositoryName={repositoryName}
              onReplace={onReplace}
              isReplacing={isReplacing}
            />
          </TabsContent>

          <TabsContent value="failed">
            <ScrollArea className="h-72">
              <FileMessageList
                items={report.failed_items.map(item => ({
                  file_path: item.file_path,
                  message: item.error,
                }))}
                emptyText="No errors occurred during import"
                icon={XCircle}
                tone="destructive"
              />
            </ScrollArea>
          </TabsContent>

          <TabsContent value="skipped">
            <ScrollArea className="h-72">
              <FileMessageList
                items={report.skipped_items.map(item => ({
                  file_path: item.file_path,
                  message: item.reason,
                }))}
                emptyText="No files were skipped"
                icon={AlertCircle}
                tone="warning"
              />
            </ScrollArea>
          </TabsContent>
        </Tabs>

        <DialogFooter>
          <Button onClick={onClose} disabled={isReplacing}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

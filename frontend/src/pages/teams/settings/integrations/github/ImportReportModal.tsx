import type { LucideIcon } from 'lucide-react'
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
import { cn } from '@/lib/utils'
import type { BlueprintImportReport } from '@/services/githubIntegrationService'

interface ImportReportModalProps {
  isOpen: boolean
  report: BlueprintImportReport | null
  repositoryName: string
  onClose: () => void
}

type TabType = 'success' | 'unchanged' | 'failed' | 'skipped'

function firstTab(report: BlueprintImportReport | null): TabType {
  return report?.total_successful === 0 && report.total_conflicts > 0
    ? 'unchanged'
    : 'success'
}

interface FileMessageListProps {
  items: { file_path: string; message: string }[]
  emptyText: string
  icon: LucideIcon
  tone: 'warning' | 'destructive'
}

function FileMessageList({
  items,
  emptyText,
  icon: Icon,
  tone,
}: Readonly<FileMessageListProps>) {
  if (items.length === 0) {
    return (
      <p className="text-muted-foreground py-4 text-center text-sm">
        {emptyText}
      </p>
    )
  }
  return (
    <div className="space-y-2">
      {items.map(item => (
        <div
          key={item.file_path}
          className={cn(
            'rounded-md border p-3',
            tone === 'warning'
              ? 'border-warning/20 bg-warning/5'
              : 'border-destructive/20 bg-destructive/5'
          )}
        >
          <div className="flex items-start gap-3">
            <Icon
              className={cn(
                'mt-0.5 size-5 shrink-0',
                tone === 'warning' ? 'text-warning' : 'text-destructive'
              )}
            />
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium break-words">
                {item.file_path}
              </p>
              <p className="text-muted-foreground mt-0.5 text-xs break-words">
                {item.message}
              </p>
            </div>
          </div>
        </div>
      ))}
    </div>
  )
}

export function ImportReportModal({
  isOpen,
  report,
  repositoryName,
  onClose,
}: Readonly<ImportReportModalProps>) {
  const [activeTab, setActiveTab] = useState<TabType>(firstTab(report))

  useEffect(() => {
    if (isOpen) {
      setActiveTab(firstTab(report))
    }
  }, [isOpen, report])

  if (!report) return null

  return (
    <Dialog
      open={isOpen}
      onOpenChange={open => {
        if (!open) onClose()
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
              Success ({report.total_successful})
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
              {report.successful_items.length === 0 ? (
                <p className="text-muted-foreground py-4 text-center text-sm">
                  No blueprints were successfully imported
                </p>
              ) : (
                <div className="space-y-2">
                  {report.successful_items.map(item => (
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
            <ScrollArea className="h-72">
              <FileMessageList
                items={report.conflict_items.map(item => ({
                  file_path: item.file_path,
                  message: item.reason,
                }))}
                emptyText="No existing blueprints were in the way"
                icon={AlertCircle}
                tone="warning"
              />
            </ScrollArea>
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
          <Button onClick={onClose}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

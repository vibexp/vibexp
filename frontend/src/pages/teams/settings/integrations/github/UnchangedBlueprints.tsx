import { AlertCircle } from 'lucide-react'
import { type Dispatch, type SetStateAction, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ScrollArea } from '@/components/ui/scroll-area'
import type { BlueprintImportConflict } from '@/services/githubIntegrationService'

import { FileMessageList } from './FileMessageList'

interface UnchangedBlueprintsProps {
  conflicts: BlueprintImportConflict[]
  // Kept by the parent: this component unmounts when another tab is opened.
  selectedIds: string[]
  onSelectedIdsChange: Dispatch<SetStateAction<string[]>>
  repositoryName: string
  onReplace: (blueprintIds: string[]) => Promise<void>
  isReplacing: boolean
}

/**
 * The blueprints an import left alone. Those that came from another repository
 * can be selected and replaced; those edited in VibeXP cannot.
 */
export function UnchangedBlueprints({
  conflicts,
  selectedIds,
  onSelectedIdsChange,
  repositoryName,
  onReplace,
  isReplacing,
}: Readonly<UnchangedBlueprintsProps>) {
  const [isConfirming, setIsConfirming] = useState(false)

  const replaceable = conflicts.filter(
    item => item.cause === 'other_repository'
  )
  const selected = replaceable.filter(item =>
    selectedIds.includes(item.blueprint_id)
  )

  const toggle = (blueprintId: string, checked: boolean) => {
    onSelectedIdsChange(ids =>
      checked
        ? [...ids, blueprintId]
        : ids.filter(selectedId => selectedId !== blueprintId)
    )
  }

  const handleConfirm = async () => {
    await onReplace(selected.map(item => item.blueprint_id))
    setIsConfirming(false)
  }

  return (
    <>
      {replaceable.length > 0 && (
        <div className="mb-2 flex items-center justify-between gap-3">
          <p className="text-muted-foreground text-xs">
            Select the blueprints from another repository that you want to
            replace.
          </p>
          <Button
            size="sm"
            variant="outline"
            disabled={selected.length === 0 || isReplacing}
            onClick={() => {
              setIsConfirming(true)
            }}
          >
            Replace selected ({selected.length})
          </Button>
        </div>
      )}
      <ScrollArea className={replaceable.length > 0 ? 'h-60' : 'h-72'}>
        <FileMessageList
          items={conflicts.map(item => ({
            file_path: item.file_path,
            message: item.reason,
            control:
              item.cause === 'other_repository' ? (
                <Checkbox
                  className="mt-0.5"
                  aria-label={`Replace ${item.file_path}`}
                  checked={selectedIds.includes(item.blueprint_id)}
                  disabled={isReplacing}
                  onCheckedChange={checked => {
                    toggle(item.blueprint_id, checked === true)
                  }}
                />
              ) : undefined,
          }))}
          emptyText="No existing blueprints were in the way"
          icon={AlertCircle}
          tone="warning"
        />
      </ScrollArea>

      <ConfirmDialog
        open={isConfirming}
        onOpenChange={open => {
          if (!isReplacing) setIsConfirming(open)
        }}
        title={
          selected.length === 1
            ? 'Replace this blueprint?'
            : `Replace ${String(selected.length)} blueprints?`
        }
        description={
          <span className="block space-y-3">
            <span className="block">
              New content comes from{' '}
              <strong className="text-foreground">{repositoryName}</strong>:
            </span>
            <span className="block max-h-40 space-y-2 overflow-y-auto">
              {selected.map(item => (
                <span key={item.blueprint_id} className="block break-words">
                  <strong className="text-foreground">{item.file_path}</strong>
                  <br />
                  Currently from {item.source_repository}
                </span>
              ))}
            </span>
            <span className="block">
              The current content stays in the version history. The extra files
              of a replaced skill are deleted and cannot be restored.
            </span>
            <span className="block">
              This runs the whole import again, so other files of the repository
              that changed since are imported too.
            </span>
          </span>
        }
        confirmLabel="Replace"
        variant="destructive"
        onConfirm={handleConfirm}
        loading={isReplacing}
      />
    </>
  )
}

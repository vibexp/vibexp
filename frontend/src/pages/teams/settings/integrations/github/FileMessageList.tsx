import type { LucideIcon } from 'lucide-react'
import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

interface FileMessage {
  file_path: string
  message: string
  /** Shown in place of the icon, e.g. a checkbox. */
  control?: ReactNode
}

interface FileMessageListProps {
  items: FileMessage[]
  emptyText: string
  icon: LucideIcon
  tone: 'warning' | 'destructive'
}

export function FileMessageList({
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
            {item.control ?? (
              <Icon
                className={cn(
                  'mt-0.5 size-5 shrink-0',
                  tone === 'warning' ? 'text-warning' : 'text-destructive'
                )}
              />
            )}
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

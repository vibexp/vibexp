import { ArrowLeft } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'

/**
 * Shared shell for the member, team and project pages: a back link plus the
 * loading / error / content states. A page answers "not found" itself.
 */
export function DetailScaffold({
  backTo,
  backLabel,
  loading,
  error,
  errorTitle,
  children,
}: Readonly<{
  backTo: string
  backLabel: string
  loading: boolean
  error: string | null
  errorTitle: string
  children: ReactNode
}>) {
  return (
    <div className="space-y-6">
      <Link
        to={backTo}
        className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1 text-sm"
      >
        <ArrowLeft className="size-4" />
        {backLabel}
      </Link>
      {loading && (
        <div className="space-y-3">
          <Skeleton data-testid="detail-skeleton" className="h-8 w-64" />
          <Skeleton className="h-40 w-full" />
        </div>
      )}
      {!loading && error && (
        <Alert variant="destructive">
          <AlertTitle>{errorTitle}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {!loading && !error && children}
    </div>
  )
}

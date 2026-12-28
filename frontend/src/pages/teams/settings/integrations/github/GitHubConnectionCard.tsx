import { AlertTriangle, ChevronDown } from 'lucide-react'
import { useState } from 'react'

import { GitHubIcon } from '@/components/icons/GitHubIcon'
import { StatusBadge } from '@/components/StatusBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import type { GitHubConnectionStatus } from '@/services/githubConnectionApi'

interface GitHubConnectionCardProps {
  status: GitHubConnectionStatus | null
  notConnectedText: string
  /** The connection is the organization's, seen from a team. */
  inherited: boolean
  /** Team settings are read-only and legacy (#2003). */
  readOnlyLegacy?: boolean
  /** Whether the viewer may connect and disconnect. */
  canManage: boolean
  onDisconnect: () => void
  isLoading: boolean
}

function formatDate(dateString: string) {
  return new Date(dateString).toLocaleDateString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

function ConnectionTitle({
  inherited,
  readOnlyLegacy,
}: Readonly<{ inherited: boolean; readOnlyLegacy: boolean }>) {
  return (
    <CardTitle className="flex items-center gap-2 text-base">
      <GitHubIcon className="size-5" />
      GitHub Connection
      {inherited ? (
        <StatusBadge tone="neutral">From organization</StatusBadge>
      ) : (
        readOnlyLegacy && (
          <StatusBadge tone="warning">Legacy (team)</StatusBadge>
        )
      )}
    </CardTitle>
  )
}

export function GitHubConnectionSkeleton() {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <GitHubIcon className="size-5" />
          GitHub Connection
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-2">
        <Skeleton className="h-4 w-3/4" />
        <Skeleton className="h-3 w-1/2" />
      </CardContent>
    </Card>
  )
}

function notConnectedHint(
  inherited: boolean,
  canManage: boolean,
  readOnlyLegacy: boolean
): string {
  if (inherited) return 'Ask an organization owner or admin to install it.'
  if (readOnlyLegacy) {
    return 'This legacy GitHub App cannot be connected here. Remove it or manage GitHub at the organization level.'
  }
  if (!canManage) return 'Ask a team owner or admin to connect it.'
  return 'Connect your GitHub account to access repositories and enable GitHub-powered features.'
}

export function GitHubConnectionCard({
  status,
  notConnectedText,
  inherited,
  readOnlyLegacy = false,
  canManage,
  onDisconnect,
  isLoading,
}: Readonly<GitHubConnectionCardProps>) {
  const [isExpanded, setIsExpanded] = useState(false)

  if (isLoading) {
    return <GitHubConnectionSkeleton />
  }

  if (!status?.installed) {
    return (
      <Card>
        <CardHeader>
          <ConnectionTitle
            inherited={inherited}
            readOnlyLegacy={readOnlyLegacy}
          />
          <CardDescription>
            {inherited
              ? 'Your organization has a GitHub App, but it is not connected to GitHub yet.'
              : notConnectedText}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <p className="text-muted-foreground text-sm">
            {notConnectedHint(inherited, canManage, readOnlyLegacy)}
          </p>
        </CardContent>
      </Card>
    )
  }

  if (status.suspended) {
    return (
      <Alert variant="destructive">
        <AlertTriangle className="size-4" />
        <AlertTitle>GitHub Integration Suspended</AlertTitle>
        <AlertDescription>
          {inherited
            ? 'The installation of your organization’s GitHub App has been suspended. Ask an organization owner or admin to restore access.'
            : 'The GitHub App installation has been suspended. Please check your GitHub App installation settings and restore access.'}
        </AlertDescription>
      </Alert>
    )
  }

  return (
    <Card>
      <CardHeader>
        <ConnectionTitle
          inherited={inherited}
          readOnlyLegacy={readOnlyLegacy}
        />
      </CardHeader>
      <CardContent>
        <button
          type="button"
          onClick={() => {
            setIsExpanded(v => !v)
          }}
          aria-expanded={isExpanded}
          aria-controls="github-connection-details"
          className="flex w-full items-center justify-between text-left"
        >
          <span className="flex items-center gap-2 text-sm">
            <span
              className="size-2 shrink-0 rounded-full bg-success"
              data-testid="status-dot"
            />
            {'Connected as '}
            <strong>{status.account_login}</strong>
          </span>
          <ChevronDown
            className={`text-muted-foreground size-4 transition-transform duration-200 ${isExpanded ? 'rotate-180' : ''}`}
          />
        </button>

        {isExpanded && (
          <div id="github-connection-details" className="mt-4 space-y-3">
            <Separator />
            <div className="flex items-center justify-between">
              <span className="text-sm font-medium">Installation ID</span>
              <span className="text-muted-foreground font-mono text-sm">
                {status.installation_id}
              </span>
            </div>
            {status.installed_at && (
              <div className="flex items-center justify-between">
                <span className="text-sm font-medium">Connected Since</span>
                <span className="text-muted-foreground text-sm">
                  {formatDate(status.installed_at)}
                </span>
              </div>
            )}
            {canManage && !inherited && (
              <>
                <Separator />
                <div>
                  <Button
                    variant="destructive"
                    size="sm"
                    onClick={onDisconnect}
                  >
                    Disconnect GitHub
                  </Button>
                </div>
              </>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

import type { MouseEvent } from 'react'
import { useNavigate } from 'react-router'

import { RelativeTime } from '@/components/RelativeTime'
import { cn } from '@/lib/utils'
import type { Notification } from '@/services/notificationService'

/**
 * Returns a safe href string for use in anchor elements, or null if the URL
 * is not from an allowed scheme (relative paths, http, https).
 * Rejects javascript:, data:, vbscript:, and any other scheme.
 */
export function safeHref(url: string | null | undefined): string | null {
  if (!url) return null

  // Browsers strip tab/newline/CR before parsing URLs (WHATWG URL spec), so
  // strip them first and reject protocol-relative (//host) and backslash
  // (/\host) paths before accepting a same-origin relative path.
  const cleaned = url.replace(/[\t\n\r]/g, '')
  if (cleaned.startsWith('/')) {
    if (cleaned.startsWith('//') || cleaned.startsWith('/\\')) return null
    return cleaned
  }

  // Allow only http: and https: absolute URLs
  try {
    const parsed = new URL(cleaned)
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return cleaned
    }
    return null
  } catch {
    return null
  }
}

/**
 * Returns the SPA-internal path (pathname + search + hash) when `href` is a
 * relative path or points to the current app origin; returns null for external
 * origins so they open in a new tab.
 */
function internalPathFor(href: string): string | null {
  if (href.startsWith('/')) return href

  try {
    const parsed = new URL(href)
    if (
      typeof window !== 'undefined' &&
      parsed.origin === window.location.origin
    ) {
      return `${parsed.pathname}${parsed.search}${parsed.hash}`
    }
  } catch {
    return null
  }
  return null
}

function isPlainLeftClick(event: MouseEvent<HTMLAnchorElement>): boolean {
  return (
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.metaKey &&
    !event.altKey &&
    !event.ctrlKey &&
    !event.shiftKey
  )
}

interface NotificationItemProps {
  notification: Notification
  onRead: (id: string) => void
  onNavigate?: () => void
}

export function NotificationItem({
  notification,
  onRead,
  onNavigate,
}: Readonly<NotificationItemProps>) {
  const navigate = useNavigate()
  const isUnread = !notification.read_at

  const href = safeHref(notification.action_url)
  const internalPath = href !== null ? internalPathFor(href) : null
  const isExternalLink = href !== null && internalPath === null

  const handleRead = () => {
    if (isUnread) {
      onRead(notification.id)
    }
  }

  const handleLinkClick = (event: MouseEvent<HTMLAnchorElement>) => {
    handleRead()
    if (internalPath !== null && isPlainLeftClick(event)) {
      event.preventDefault()
      onNavigate?.()
      void navigate(internalPath)
    }
  }

  const sharedClassName = cn(
    'flex flex-col gap-1 px-4 py-3 text-sm transition-colors hover:bg-accent focus:bg-accent focus:outline-none',
    isUnread && 'bg-muted/50'
  )

  const content = (
    <>
      <div className="flex items-start justify-between gap-2">
        <span
          className={cn(
            'line-clamp-1 flex-1',
            isUnread ? 'font-semibold' : 'font-medium'
          )}
        >
          {isUnread && (
            <span className="mr-1.5 inline-block size-1.5 rounded-full bg-primary align-middle" />
          )}
          {notification.title}
        </span>
        <span className="text-muted-foreground shrink-0 text-xs">
          <RelativeTime value={notification.created_at} />
        </span>
      </div>
      {notification.body && (
        <p className="text-muted-foreground line-clamp-2 text-xs">
          {notification.body}
        </p>
      )}
    </>
  )

  if (href !== null) {
    return (
      <a
        href={internalPath ?? href}
        onClick={handleLinkClick}
        target={isExternalLink ? '_blank' : undefined}
        rel={isExternalLink ? 'noopener noreferrer' : undefined}
        className={sharedClassName}
      >
        {content}
      </a>
    )
  }

  return (
    <button type="button" onClick={handleRead} className={sharedClassName}>
      {content}
    </button>
  )
}

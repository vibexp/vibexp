import { Fragment } from 'react'
import { Navigate, Route, Routes, useLocation, useParams } from 'react-router'

import { AdminAccounts } from '@/pages/admin/accounts/AdminAccounts'
import { AdminDashboard } from '@/pages/admin/AdminDashboard'
import { AdminAudit } from '@/pages/admin/audit/AdminAudit'
import { AdminOrganizations } from '@/pages/admin/organizations/AdminOrganizations'
import { AdminAISummarySettings } from '@/pages/admin/settings/ai-summary/AdminAISummarySettings'
import { AdminAuditLogSettings } from '@/pages/admin/settings/audit-log/AdminAuditLogSettings'
import { AdminAuthSettings } from '@/pages/admin/settings/auth/AdminAuthSettings'
import { AdminEmailSettings } from '@/pages/admin/settings/email/AdminEmailSettings'
import { AdminSearchSettings } from '@/pages/admin/settings/search/AdminSearchSettings'
import { AdminSiteInfoSettings } from '@/pages/admin/settings/site-info/AdminSiteInfoSettings'

/** The record pages that moved to the Organization area (#1777). */
const RECORD_PAGES = [
  ['users', '/organization/members'],
  ['teams', '/organization/teams'],
  ['projects', '/organization/projects'],
] as const

/**
 * Sends an old record address to the organization's page. Of the query only
 * `search` (lists) and `tab` (records) mean the same there.
 */
function MovedPage({ to }: Readonly<{ to: string }>) {
  const { id } = useParams<{ id: string }>()
  const { search } = useLocation()
  const key = id ? 'tab' : 'search'
  const value = new URLSearchParams(search).get(key)
  return (
    <Navigate
      to={{
        pathname: id ? `${to}/${encodeURIComponent(id)}` : to,
        search: value ? new URLSearchParams({ [key]: value }).toString() : '',
      }}
      replace
    />
  )
}

/**
 * Routes for the instance-admin portal, relative to the `/admin/*` mount point
 * in `App.tsx`: the dashboard, the instance audit log (#1517) and the
 * instance's settings, in the sidebar's order. Users, teams and projects are
 * in the Organization area (#1777); their old addresses redirect there.
 */
export function AdminRoutes() {
  return (
    <Routes>
      <Route index element={<AdminDashboard />} />
      {RECORD_PAGES.map(([from, to]) => (
        <Fragment key={from}>
          <Route path={from} element={<MovedPage to={to} />} />
          <Route path={`${from}/:id`} element={<MovedPage to={to} />} />
        </Fragment>
      ))}
      <Route path="organizations" element={<AdminOrganizations />} />
      <Route path="accounts" element={<AdminAccounts />} />
      <Route path="audit" element={<AdminAudit />} />
      <Route path="settings/site-info" element={<AdminSiteInfoSettings />} />
      <Route path="settings/email" element={<AdminEmailSettings />} />
      <Route path="settings/search" element={<AdminSearchSettings />} />
      <Route path="settings/ai-summary" element={<AdminAISummarySettings />} />
      <Route path="settings/auth" element={<AdminAuthSettings />} />
      <Route path="settings/audit-log" element={<AdminAuditLogSettings />} />
      <Route path="*" element={<AdminNotFound />} />
    </Routes>
  )
}

/**
 * In-shell 404 so an unknown `/admin/**` path keeps the admin chrome instead of
 * bouncing the admin out to the product app's NotFound.
 */
function AdminNotFound() {
  return (
    <div className="space-y-2">
      <h1 className="text-xl font-semibold">Page not found</h1>
      <p className="text-muted-foreground text-sm">
        That admin page does not exist.
      </p>
    </div>
  )
}

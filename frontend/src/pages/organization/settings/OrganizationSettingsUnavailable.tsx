import { useLocation } from 'react-router'

import { PageHeader } from '@/components/PageHeader'
import { NotFound } from '@/pages/errors/NotFound'

import { ORGANIZATION_GITHUB_PATH } from './organization-settings-cards'

/**
 * The settings section for someone who may not change the settings: not found.
 * Except on the way back from GitHub (#1765). The App is installed there by
 * then, so a plain "not found" would hide that VibeXP did not connect it.
 */
export function OrganizationSettingsUnavailable() {
  const { pathname, search } = useLocation()
  // Not `update`: that is a change to an App that may well be connected.
  const params = new URLSearchParams(search)
  const fromGitHub =
    pathname === ORGANIZATION_GITHUB_PATH &&
    params.has('installation_id') &&
    params.get('setup_action') === 'install'
  if (!fromGitHub) return <NotFound />

  return (
    <PageHeader
      title="GitHub is not connected"
      description="The App was installed on GitHub, but you may not change the organization's settings, so VibeXP did not connect it. Ask an owner or admin of the organization to connect it on the GitHub App page, or uninstall the App on GitHub."
    />
  )
}

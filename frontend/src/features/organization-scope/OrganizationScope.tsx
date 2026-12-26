import { Fragment, type ReactNode } from 'react'

import { useOrganization } from '@/contexts/OrganizationContext'
import { ProjectProvider } from '@/contexts/ProjectContext'
import { TeamProvider } from '@/contexts/TeamContext'

import { SuspendedOrganizationPage } from './SuspendedOrganizationPage'

/**
 * The part of the app that belongs to one organization. Keyed on it, so that
 * switching mounts everything below afresh and nothing a component held of the
 * previous organization survives. Every context that holds team or project data
 * has to be inside.
 */
export function OrganizationScope({
  children,
}: Readonly<{ children: ReactNode }>) {
  const { currentOrganization } = useOrganization()

  if (currentOrganization?.status === 'suspended') {
    return <SuspendedOrganizationPage organization={currentOrganization} />
  }
  return (
    <Fragment key={currentOrganization?.id ?? 'none'}>
      <TeamProvider>
        <ProjectProvider>{children}</ProjectProvider>
      </TeamProvider>
    </Fragment>
  )
}

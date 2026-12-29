import type { ReactNode } from 'react'
import { useCallback } from 'react'
import { useNavigate, useParams } from 'react-router'

import { useBreadcrumbLeaf } from '@/components/layout/ShellContext'
import { PageHeader } from '@/components/PageHeader'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useAuth } from '@/contexts/useAuth'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import { formatDate } from '@/lib/time'
import { NotFound } from '@/pages/errors/NotFound'
import { adminService } from '@/services/adminService'

import { AccountSection } from '../account/AccountSection'
import { DetailScaffold } from '../DetailScaffold'
import { ROLE_LABELS } from '../organizationMemberColumns'
import { useRecord } from '../useRecord'
import { useTabParam } from '../useTabParam'
import { MemberLinkActions } from './MemberLinkActions'
import { MemberOverviewTab } from './MemberOverviewTab'
import { MemberTeamsTab } from './MemberTeamsTab'
import type { OrganizationMemberProfile } from './organizationMemberDetailService'
import { organizationMemberDetailService } from './organizationMemberDetailService'

const TABS = ['overview', 'teams', 'account'] as const

function MemberFacts({
  profile,
}: Readonly<{ profile: OrganizationMemberProfile }>) {
  const { member, teams, needs_setup } = profile
  return (
    <Card>
      <CardContent className="grid grid-cols-1 gap-4 py-4 sm:grid-cols-4">
        <div>
          <p className="text-muted-foreground text-xs">Role</p>
          <p className="text-sm">{ROLE_LABELS[member.role]}</p>
        </div>
        <div>
          <p className="text-muted-foreground text-xs">Joined</p>
          <p className="text-sm">{formatDate(member.joined_at)}</p>
        </div>
        <div>
          <p className="text-muted-foreground text-xs">Teams</p>
          <p className="text-sm tabular-nums">{teams.length}</p>
        </div>
        <div>
          <p className="text-muted-foreground text-xs">Sign-in</p>
          {needs_setup ? (
            <Badge variant="outline">Needs a setup link</Badge>
          ) : (
            <p className="text-sm">Set up</p>
          )}
        </div>
      </CardContent>
    </Card>
  )
}

function LoadError({
  title,
  error,
}: Readonly<{ title: string; error: string | null }>) {
  if (!error) return null
  return (
    <Alert variant="destructive">
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>{error}</AlertDescription>
    </Alert>
  )
}

type MemberTab = (typeof TABS)[number]

/**
 * The organization membership half: the facts and tabs once the member has
 * loaded, otherwise why it has not (not a member, or a load error) followed by
 * the account panel when there is one.
 */
function MemberBody({
  organization,
  profile,
  member,
  accountPanel,
  tab,
  onTabChange,
  linkTeams,
}: Readonly<{
  organization: CurrentUserOrganization
  profile: OrganizationMemberProfile | null
  member: { notFound: boolean; error: string | null }
  accountPanel: ReactNode
  tab: MemberTab
  onTabChange: (tab: string) => void
  linkTeams: boolean
}>) {
  if (!profile) {
    return (
      <>
        {member.notFound && (
          <p className="text-muted-foreground text-sm">
            This person is not a member of {organization.name}.
          </p>
        )}
        <LoadError title="Failed to load the member" error={member.error} />
        {accountPanel}
      </>
    )
  }

  const openTab = tab === 'account' && !accountPanel ? 'overview' : tab
  return (
    <>
      <MemberFacts profile={profile} />
      <Tabs value={openTab} onValueChange={onTabChange} className="space-y-6">
        <TabsList>
          <TabsTrigger value="overview">Overview</TabsTrigger>
          <TabsTrigger value="teams">Teams</TabsTrigger>
          {accountPanel && <TabsTrigger value="account">Account</TabsTrigger>}
        </TabsList>
        <TabsContent value="overview">
          <MemberOverviewTab
            organizationId={organization.id}
            userId={profile.member.user_id}
          />
        </TabsContent>
        <TabsContent value="teams">
          <MemberTeamsTab teams={profile.teams} linkTeams={linkTeams} />
        </TabsContent>
        <TabsContent value="account">{accountPanel}</TabsContent>
      </Tabs>
    </>
  )
}

/**
 * One person in the organization (#1777). Holders of `org.member.role.update`
 * see the member within the organization's shared teams. Instance admins also
 * get the account itself: for someone outside the organization that is all
 * there is. Each half is shown only once its own endpoint has answered, so the
 * server decides who sees what.
 */
export function OrganizationMemberDetail({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { userId = '' } = useParams<{ userId: string }>()
  const navigate = useNavigate()
  const { user: caller } = useAuth()
  const { can } = useOrganizationPermissions(organization)
  const canSeeMember = can('org.member.role.update')
  const isInstanceAdmin = caller?.is_instance_admin === true
  const [tab, setTab] = useTabParam(TABS)

  const loadMember = useCallback(
    () => organizationMemberDetailService.get(organization.id, userId),
    [organization.id, userId]
  )
  const loadAccount = useCallback(() => adminService.getUser(userId), [userId])
  const member = useRecord(
    canSeeMember ? loadMember : null,
    'Failed to load the member'
  )
  const account = useRecord(
    isInstanceAdmin ? loadAccount : null,
    'Failed to load the account'
  )

  // The account first: an edit in the Account tab updates it at once.
  const person = account.data ?? member.data?.member
  const title = person ? person.name || person.email : 'Member'
  useBreadcrumbLeaf(person ? ['Members', title] : null)

  const loading = member.loading || account.loading
  const nothing =
    !member.data && !account.data && !member.error && !account.error
  if (!loading && nothing) return <NotFound />

  const profile = member.data
  const accountPanel = account.data ? (
    <AccountSection
      user={account.data}
      onChanged={user => {
        account.setData(user)
        void member.refresh()
      }}
      onRefresh={() => {
        void account.refresh()
        void member.refresh()
      }}
      onDeleted={() => {
        void navigate('/organization/members')
      }}
    />
  ) : (
    account.error && (
      <LoadError title="Failed to load the account" error={account.error} />
    )
  )

  return (
    <DetailScaffold
      backTo="/organization/members"
      backLabel="Back to members"
      loading={loading}
      // A loaded account stays usable when the member cannot be read.
      error={account.data ? null : member.error}
      errorTitle="Failed to load the member"
    >
      <PageHeader
        title={title}
        description={person?.name ? person.email : undefined}
        actions={
          // An instance admin has the fuller link actions in the Account tab.
          profile && !account.data && profile.member.user_id !== caller?.id ? (
            <MemberLinkActions
              organizationId={organization.id}
              profile={profile}
            />
          ) : undefined
        }
      />

      <MemberBody
        organization={organization}
        profile={profile}
        member={member}
        accountPanel={accountPanel}
        tab={tab}
        onTabChange={setTab}
        linkTeams={can('org.team.manage')}
      />
    </DetailScaffold>
  )
}

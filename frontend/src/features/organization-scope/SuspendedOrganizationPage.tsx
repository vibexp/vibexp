import { Building2, LogOut, Shield } from 'lucide-react'
import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { useOrganization } from '@/contexts/OrganizationContext'
import { useAuth } from '@/contexts/useAuth'
import { PublicPageBrand } from '@/features/site-info/PublicPageBrand'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'

/** What a user sees instead of the workspace of a suspended organization. */
export function SuspendedOrganizationPage({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { user, logout } = useAuth()
  const { organizations, switchOrganization } = useOrganization()
  const others = organizations.filter(
    o => o.id !== organization.id && o.status === 'active'
  )

  return (
    <div className="bg-background flex min-h-screen items-start justify-center px-4 py-12 sm:py-20">
      <div className="w-full max-w-xl space-y-6">
        <PublicPageBrand />
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Building2 className="size-5" />
              {organization.name} is suspended
            </CardTitle>
            <CardDescription>
              Its teams and their content cannot be opened while it is
              suspended. Nothing was deleted. Ask an administrator of this
              instance to lift the suspension.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            {others.map(other => (
              <Button
                key={other.id}
                size="sm"
                className="max-w-full"
                onClick={() => {
                  switchOrganization(other.id)
                }}
              >
                <span className="truncate">Switch to {other.name}</span>
              </Button>
            ))}
            {user?.is_instance_admin && (
              <Button asChild size="sm" variant="outline">
                <Link to="/admin">
                  <Shield className="mr-2 size-4" />
                  Admin portal
                </Link>
              </Button>
            )}
            <Button size="sm" variant="outline" onClick={logout}>
              <LogOut className="mr-2 size-4" />
              Sign out
            </Button>
          </CardContent>
        </Card>
      </div>
    </div>
  )
}

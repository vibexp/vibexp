import { Search } from 'lucide-react'
import { useCallback, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { AccountSection } from '@/pages/organization/account/AccountSection'
import { adminService, type AdminUserDetail } from '@/services/adminService'
import { ApiError } from '@/types/errors'
import { getErrorMessage } from '@/utils/errorHandling'

/**
 * Instance-admin account actions by exact email lookup (#1783, #1786).
 *
 * The instance admin does not browse organization member lists; they look up
 * an account by its exact email address and see only its status, sign-in
 * methods and organization names.
 */
export function AdminAccounts() {
  const [email, setEmail] = useState('')
  const [searching, setSearching] = useState(false)
  const [notFound, setNotFound] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [account, setAccount] = useState<AdminUserDetail | null>(null)

  const lookup = useCallback(async (address: string) => {
    const trimmed = address.trim()
    if (!trimmed) {
      setError('Enter an email address to look up.')
      return
    }
    setSearching(true)
    setError(null)
    setNotFound(false)
    try {
      const found = await adminService.lookupUser(trimmed)
      setAccount(found)
    } catch (err: unknown) {
      setAccount(null)
      if (err instanceof ApiError && err.status === 404) {
        setNotFound(true)
        return
      }
      setError(getErrorMessage(err, 'Failed to look up account'))
    } finally {
      setSearching(false)
    }
  }, [])

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    void lookup(email)
  }

  const handleRefresh = useCallback(() => {
    if (!account) return
    void adminService
      .getUser(account.id)
      .then(setAccount)
      .catch((err: unknown) => {
        setError(getErrorMessage(err, 'Failed to refresh account'))
      })
  }, [account])

  const handleDeleted = useCallback(() => {
    setAccount(null)
    setNotFound(false)
    setError(null)
  }, [])

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="text-base">Look up an account</CardTitle>
        </CardHeader>
        <CardContent>
          <form
            onSubmit={handleSubmit}
            className="flex flex-col gap-3 sm:flex-row sm:items-end"
          >
            <div className="flex-1 space-y-2">
              <Label htmlFor="admin-account-lookup-email">Email address</Label>
              <Input
                id="admin-account-lookup-email"
                type="email"
                value={email}
                onChange={e => {
                  setEmail(e.target.value)
                }}
                placeholder="person@example.com"
                required
              />
              <p className="text-muted-foreground text-xs">
                Exact email match only. Instance admins cannot browse member
                lists across organizations.
              </p>
            </div>
            <Button type="submit" disabled={searching}>
              <Search className="mr-2 size-4" aria-hidden />
              {searching ? 'Looking up…' : 'Look up'}
            </Button>
          </form>
        </CardContent>
      </Card>

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {notFound && (
        <Alert data-testid="admin-account-not-found">
          <AlertDescription>
            No account matches that exact email address.
          </AlertDescription>
        </Alert>
      )}

      {account && (
        <div className="space-y-6" data-testid="admin-account-result">
          <Card>
            <CardContent className="flex flex-col gap-3 py-4 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <h2 className="text-lg font-semibold">{account.name}</h2>
                <p className="text-muted-foreground text-sm">{account.email}</p>
              </div>
              <div className="space-y-1 sm:text-right">
                <p className="text-muted-foreground text-xs">Organizations</p>
                {account.organizations.length === 0 ? (
                  <p className="text-muted-foreground text-sm">None</p>
                ) : (
                  <div
                    className="flex flex-wrap gap-1.5 sm:justify-end"
                    data-testid="admin-account-organizations"
                  >
                    {account.organizations.map(org => (
                      <Badge key={org.id} variant="outline">
                        {org.name}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>
            </CardContent>
          </Card>

          <AccountSection
            user={account}
            onChanged={setAccount}
            onRefresh={handleRefresh}
            onDeleted={handleDeleted}
          />
        </div>
      )}
    </div>
  )
}

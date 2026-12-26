import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

export function TeamUnavailable() {
  return (
    <Alert variant="destructive">
      <AlertTitle>Team unavailable</AlertTitle>
      <AlertDescription>
        This team does not exist, or you are not a member of it.
      </AlertDescription>
    </Alert>
  )
}

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import type { EmbeddingCoverageResponse } from '@/services/embeddingProviderService'

type SwitchOver = NonNullable<EmbeddingCoverageResponse['switch_over']>

function describe(over: SwitchOver): { title: string; text: string } | null {
  const documents = `${over.embedded_count.toLocaleString()} document${
    over.embedded_count === 1 ? '' : 's'
  }`
  switch (over.status) {
    case 'pending':
      return over.is_switched
        ? {
            title: 'Waiting to embed what is missing',
            text: `Documents without an embedding get one with ${over.model}. Search keeps working meanwhile.`,
          }
        : {
            title: `Waiting to switch to ${over.model}`,
            text: "This team moves to its organization's embedding provider. Search keeps working meanwhile.",
          }
    case 'running':
      return {
        title: over.is_switched
          ? 'Embedding what is missing'
          : `Switching to ${over.model}`,
        text: `${documents} embedded so far. Search keeps working meanwhile.`,
      }
    case 'failed':
      return {
        title: over.is_switched
          ? 'Some documents could not be embedded'
          : `The switch to ${over.model} did not finish`,
        text: 'Search works as it did before. An owner or admin of your organization can see why and start it again.',
      }
    default:
      return over.is_switched
        ? null
        : {
            title: `Your organization uses ${over.model}`,
            text: 'This team is not switched to it yet. An owner or admin of your organization can start that.',
          }
  }
}

/** Where the team stands in moving onto its organization's provider (#1766). */
export function SwitchOverNotice({
  switchOver,
}: Readonly<{ switchOver: SwitchOver }>) {
  const notice = describe(switchOver)
  if (!notice) return null
  return (
    <Alert role="status">
      <AlertTitle>{notice.title}</AlertTitle>
      <AlertDescription>{notice.text}</AlertDescription>
    </Alert>
  )
}

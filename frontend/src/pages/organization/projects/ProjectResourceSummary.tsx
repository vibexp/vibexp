import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import type { AdminProjectResourceCounts } from '@/services/adminService'

const TYPES = {
  prompts: { singular: 'prompt', plural: 'prompts', label: 'Prompts' },
  memories: { singular: 'memory', plural: 'memories', label: 'Memories' },
  artifacts: { singular: 'artifact', plural: 'artifacts', label: 'Artifacts' },
  blueprints: {
    singular: 'blueprint',
    plural: 'blueprints',
    label: 'Blueprints',
  },
  feed_items: {
    singular: 'feed item',
    plural: 'feed items',
    label: 'Feed items',
  },
} as const satisfies Record<
  // Every type the API counts: one added there and missing here fails `tsc`.
  Exclude<keyof AdminProjectResourceCounts, 'total'>,
  { singular: string; plural: string; label: string }
>
const BREAKDOWN = (Object.keys(TYPES) as (keyof typeof TYPES)[]).map(key => ({
  key,
  ...TYPES[key],
}))

const count = (n: number, singular: string, plural: string) =>
  `${String(n)} ${n === 1 ? singular : plural}`

/**
 * The "Resources" cell of the organization's projects list (#1144): the project-scoped
 * total, with the per-type breakdown in a tooltip. Counts only — never titles
 * or slugs.
 *
 * The breakdown is also the trigger's accessible name, so it is not
 * tooltip-only. The trigger is a real inline-flex box: a `display: contents`
 * trigger has no box for floating-ui to measure and anchors the tooltip on the
 * viewport origin (#891).
 */
export function ProjectResourceSummary({
  counts,
}: Readonly<{ counts: AdminProjectResourceCounts }>) {
  const breakdown = BREAKDOWN.map(type =>
    count(counts[type.key], type.singular, type.plural)
  ).join(', ')
  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger asChild>
          <span
            role="img"
            aria-label={`${count(counts.total, 'resource', 'resources')}: ${breakdown}`}
            className="inline-flex text-sm tabular-nums"
          >
            {counts.total}
          </span>
        </TooltipTrigger>
        <TooltipContent>
          <dl className="grid grid-cols-[auto_auto] gap-x-3 gap-y-0.5">
            {BREAKDOWN.map(type => (
              <div key={type.key} className="contents">
                <dt>{type.label}</dt>
                <dd className="text-right tabular-nums">{counts[type.key]}</dd>
              </div>
            ))}
          </dl>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

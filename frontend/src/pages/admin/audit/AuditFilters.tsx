import type { ReactNode } from 'react'

import type { DateRangeValue } from '@/components/ui/date-range'
import { AdminFilterBar } from '@/pages/admin/AdminFilterBar'
import { GroupHeading } from '@/pages/admin/filters/GroupHeading'

import { AuditChoiceFilter } from './AuditChoiceFilter'
import {
  AUDIT_OUTCOMES,
  AUDIT_RESOURCE_TYPES,
  AUDIT_SOURCES,
} from './auditListParams'
import { outcomeLabel, sourceLabel } from './auditPresentation'
import {
  AUDIT_OPERATION_GROUPS,
  AUDIT_OPERATIONS,
  type AuditOperation,
} from './operationLabels'

const SOURCE_CHOICES = AUDIT_SOURCES.map(value => ({
  value,
  label: sourceLabel(value),
}))
const OUTCOME_CHOICES = AUDIT_OUTCOMES.map(value => ({
  value,
  label: outcomeLabel(value),
}))

/**
 * At phone width every picker takes the full row and the operation filter and
 * date range share one row in equal halves, so the bar has no ragged gutter.
 * From sm up the date trigger is as wide as its label (at most 180px) and Clear
 * is a short "Clear", which keep the actions on the second row at 1280 with a
 * filter applied (#1551).
 */
export const PICKER_WIDTH = 'w-full sm:w-[200px]'
const HALF_WIDTH = 'w-[calc(50%-0.25rem)] sm:w-[180px]'
const DATE_WIDTH = 'w-[calc(50%-0.25rem)] sm:w-auto sm:max-w-[180px]'

export interface AuditFiltersProps {
  /** Uncommitted free text; the page debounces it into the URL as `q`. */
  searchInput: string
  onSearchInputChange: (value: string) => void
  /** The range in effect: the URL's, or the default last seven days. */
  range: DateRangeValue
  onRangeChange: (value: DateRangeValue) => void
  /** The user, team and project pickers. */
  pickers: ReactNode
  /** The operations this log can contain, and so offers as a filter. */
  offeredOperations: readonly AuditOperation[]
  operations: readonly string[]
  onOperationsChange: (value: string[]) => void
  resourceType: string
  onResourceTypeChange: (value: string) => void
  sources: readonly string[]
  onSourcesChange: (value: string[]) => void
  outcomes: readonly string[]
  onOutcomesChange: (value: string[]) => void
  onClear: () => void
  hasActiveFilters: boolean
  /** The saved filters control. */
  presets?: ReactNode
  /** The CSV export of the filtered log. */
  actions?: ReactNode
}

/**
 * The audit log's filter bar (#1517): free text, the date range, pickers for
 * the user, team and project (each log brings its own; the URL keeps the id),
 * the grouped operation filter, and — under Advanced — resource type, channel
 * and outcome.
 */
export function AuditFilters(props: Readonly<AuditFiltersProps>) {
  const advancedActiveCount =
    (props.resourceType ? 1 : 0) +
    (props.sources.length > 0 ? 1 : 0) +
    (props.outcomes.length > 0 ? 1 : 0)

  const advanced = (
    <>
      <div className="space-y-1.5">
        <GroupHeading>Resource type</GroupHeading>
        <AuditChoiceFilter
          value={props.resourceType ? [props.resourceType] : []}
          onChange={value => {
            props.onResourceTypeChange(value[0] ?? '')
          }}
          options={AUDIT_RESOURCE_TYPES}
          multiple={false}
          label="Filter by resource type"
          allLabel="All resource types"
          noun="resource types"
          className="w-full"
        />
      </div>
      <div className="space-y-1.5">
        <GroupHeading>Channel</GroupHeading>
        <AuditChoiceFilter
          value={props.sources}
          onChange={props.onSourcesChange}
          options={SOURCE_CHOICES}
          label="Filter by channel"
          allLabel="All channels"
          noun="channels"
          className="w-full"
        />
      </div>
      <div className="space-y-1.5">
        <GroupHeading>Outcome</GroupHeading>
        <AuditChoiceFilter
          value={props.outcomes}
          onChange={props.onOutcomesChange}
          options={OUTCOME_CHOICES}
          label="Filter by outcome"
          allLabel="All outcomes"
          noun="outcomes"
          className="w-full"
        />
      </div>
    </>
  )

  return (
    <AdminFilterBar
      searchInput={props.searchInput}
      onSearchInputChange={props.onSearchInputChange}
      searchPlaceholder="Search resource, email or IP…"
      searchLabel="Search the audit log"
      created={props.range}
      onCreatedChange={props.onRangeChange}
      createdLabel="Filter by date"
      createdClassName={DATE_WIDTH}
      compactClear
      onClear={props.onClear}
      hasActiveFilters={props.hasActiveFilters}
      advanced={advanced}
      advancedActiveCount={advancedActiveCount}
      actions={props.actions}
      presets={props.presets}
    >
      {props.pickers}
      <AuditChoiceFilter
        value={props.operations}
        onChange={props.onOperationsChange}
        options={props.offeredOperations.map(value => ({
          value,
          ...AUDIT_OPERATIONS[value],
        }))}
        groups={AUDIT_OPERATION_GROUPS}
        label="Filter by operation"
        allLabel="All operations"
        noun="operations"
        searchable
        className={HALF_WIDTH}
      />
    </AdminFilterBar>
  )
}

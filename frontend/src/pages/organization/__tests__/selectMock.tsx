import type { ReactNode } from 'react'

/**
 * A native `<select>` in place of the Radix one: jsdom cannot open a Radix
 * Select (and one inside a Dialog exhausts the heap), while a native select is
 * driven with `selectOptions`. Used through `vi.mock('@/components/ui/select')`.
 */
export const selectMock = {
  Select: ({
    value,
    onValueChange,
    disabled,
    children,
  }: {
    value: string
    onValueChange: (value: string) => void
    disabled?: boolean
    children: ReactNode
  }) => (
    <select
      value={value}
      disabled={disabled}
      aria-label="select"
      onChange={event => {
        onValueChange(event.target.value)
      }}
    >
      {children}
    </select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: ReactNode }) => (
    <option value={value}>{children}</option>
  ),
}

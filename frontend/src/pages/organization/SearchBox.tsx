import { Search } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import { Input } from '@/components/ui/input'

const SEARCH_DEBOUNCE_MS = 400

interface SearchBoxProps {
  value: string
  onChange: (value: string) => void
  placeholder: string
  /** The accessible name of the input. */
  label: string
}

/**
 * The debounced search box of the Organization area's lists: it reports a
 * value once typing pauses, so each keystroke is not a request.
 */
export function SearchBox({
  value,
  onChange,
  placeholder,
  label,
}: Readonly<SearchBoxProps>) {
  const [input, setInput] = useState(value)
  // The latest callback, so a re-render (the list loading) does not restart
  // the debounce.
  const onChangeRef = useRef(onChange)
  useEffect(() => {
    onChangeRef.current = onChange
  })

  useEffect(() => {
    setInput(value)
  }, [value])

  useEffect(() => {
    if (input === value) return
    const timer = setTimeout(() => {
      onChangeRef.current(input)
    }, SEARCH_DEBOUNCE_MS)
    return () => {
      clearTimeout(timer)
    }
  }, [input, value])

  return (
    <div className="relative max-w-[420px]">
      <Search className="text-muted-foreground absolute left-2.5 top-1/2 size-4 -translate-y-1/2" />
      <Input
        value={input}
        onChange={event => {
          setInput(event.target.value)
        }}
        placeholder={placeholder}
        aria-label={label}
        className="pl-8"
      />
    </div>
  )
}

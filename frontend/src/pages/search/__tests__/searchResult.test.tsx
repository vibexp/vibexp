import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import type { SearchResultItem } from '@/services/searchService'

import { SearchResultCard } from '../searchResult'

const item = {
  id: 'p1',
  chunk_id: 'c1',
  type: 'prompt',
  title: 'Deploy checklist',
  slug: 'deploy-checklist',
  team_id: 'team-1',
  team_name: 'Engineering',
  team_slug: 'engineering',
  shared: false,
  excerpt:
    '## Before you **deploy**\nRun `make test` and read [the guide](https://example.com).',
  project_name: '',
} as unknown as SearchResultItem

function renderCard(
  query: string,
  overrides: Partial<SearchResultItem> = {},
  onOpenSharedTeam?: (teamId: string) => void
) {
  return render(
    <MemoryRouter>
      <SearchResultCard
        item={{ ...item, ...overrides }}
        query={query}
        expanded={false}
        onToggleExpand={vi.fn()}
        onOpenSharedTeam={onOpenSharedTeam}
      />
    </MemoryRouter>
  )
}

describe('SearchResultCard', () => {
  it('shows the excerpt as plain text, without its markdown syntax', () => {
    renderCard('')

    expect(
      screen.getByText('Before you deploy Run make test and read the guide.')
    ).toBeInTheDocument()
  })

  it('marks the query terms in the title and the excerpt', () => {
    const { container } = renderCard('deploy')

    const marks = [...container.querySelectorAll('mark')].map(
      mark => mark.textContent
    )
    expect(marks).toEqual(['Deploy', 'deploy'])
  })

  it('does not show a shared-team badge for same-team results', () => {
    renderCard('')
    expect(
      screen.queryByTestId('search-result-shared-team')
    ).not.toBeInTheDocument()
  })

  it('shows the source team badge on shared hits and switches team on plain left-click', async () => {
    const onOpenSharedTeam = vi.fn()
    const user = userEvent.setup()
    renderCard(
      '',
      {
        shared: true,
        team_id: 'team-org',
        team_name: 'Org Handbook',
        team_slug: 'org-handbook',
      },
      onOpenSharedTeam
    )

    expect(screen.getByTestId('search-result-shared-team')).toHaveTextContent(
      'Org Handbook'
    )

    const link = screen.getByRole('link')
    // Modified click (open in new tab) must not switch the current tab's team.
    fireEvent.click(link, { ctrlKey: true })
    expect(onOpenSharedTeam).not.toHaveBeenCalled()

    await user.click(link)
    expect(onOpenSharedTeam).toHaveBeenCalledTimes(1)
    expect(onOpenSharedTeam).toHaveBeenCalledWith('team-org')
  })

  it('does not call onOpenSharedTeam when clicking a same-team hit', async () => {
    const onOpenSharedTeam = vi.fn()
    const user = userEvent.setup()
    renderCard('', { shared: false }, onOpenSharedTeam)

    await user.click(screen.getByRole('link'))
    expect(onOpenSharedTeam).not.toHaveBeenCalled()
  })
})

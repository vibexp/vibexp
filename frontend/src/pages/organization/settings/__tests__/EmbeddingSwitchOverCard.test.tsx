import { act, fireEvent, render, screen, within } from '@testing-library/react'
import type { Mocked } from 'vitest'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '@/types/errors'

import type { EmbeddingSwitchOver } from '../embeddingProviderService'
import { organizationEmbeddingService } from '../embeddingProviderService'
import { EmbeddingSwitchOverCard } from '../EmbeddingSwitchOverCard'
import { SWITCH_POLL_INTERVAL_MS } from '../useSwitchOver'
import { switchOver, switchTeam } from './embeddingFixtures'

const handleError = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('../embeddingProviderService', () => ({
  organizationEmbeddingService: {
    getSwitchOver: vi.fn(),
    startSwitchOver: vi.fn(),
  },
}))
const service = organizationEmbeddingService as Mocked<
  typeof organizationEmbeddingService
>

async function flush(ms = 0) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

async function renderCard() {
  const view = render(<EmbeddingSwitchOverCard organizationId="org-1" />)
  await flush()
  return view
}

describe('EmbeddingSwitchOverCard', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('says how many teams and documents a switch embeds, and starts it only after a confirmation', async () => {
    service.getSwitchOver.mockResolvedValue(
      switchOver(
        [
          switchTeam({ missing_count: 10 }),
          switchTeam({
            team_id: 'team-2',
            name: 'Sales',
            previous_model: 'old-model',
            missing_count: 1200,
          }),
          switchTeam({
            team_id: 'team-3',
            name: 'Done',
            is_switched: true,
            status: 'done',
            can_start: false,
            missing_count: 0,
          }),
        ],
        { total_count: 4, can_start_count: 1, missing_count: 5 }
      )
    )
    service.startSwitchOver.mockResolvedValue(switchOver([]))
    await renderCard()

    expect(screen.getByTestId('switch-preview')).toHaveTextContent(
      'Switching all embeds up to 1,215 documents of 2 teams and 1 private workspace.'
    )
    expect(
      screen.getByText(
        'Until it is switched, it searches with its own model old-model.'
      )
    ).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Switch all' }))
    const dialog = screen.getByRole('alertdialog')
    expect(dialog).toHaveTextContent(
      'sends up to 1,215 documents of 2 teams and 1 private workspace'
    )
    expect(service.startSwitchOver).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Start' }))
    await flush()
    expect(service.startSwitchOver).toHaveBeenCalledExactlyOnceWith(
      'org-1',
      null
    )
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('does not count a team that only misses skipped documents, but lets it be tried again', async () => {
    service.getSwitchOver.mockResolvedValue(
      switchOver([
        switchTeam({
          is_switched: true,
          status: 'done',
          missing_count: 2,
          skipped_count: 2,
        }),
      ])
    )
    await renderCard()

    expect(screen.getByText('There is nothing to switch.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Switch all' })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Embed missing: Platform' })
    ).toBeInTheDocument()
  })

  it('retries one failed team and says why it failed', async () => {
    service.getSwitchOver.mockResolvedValue(
      switchOver([
        switchTeam({ status: 'failed', failure_reason: 'provider_rejected' }),
      ])
    )
    service.startSwitchOver.mockResolvedValue(
      switchOver([switchTeam({ status: 'pending', can_start: false })])
    )
    await renderCard()

    expect(screen.getByText('Failed')).toBeInTheDocument()
    expect(screen.getByText(/refused the requests/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Retry: Platform' }))
    fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    await flush()

    expect(service.startSwitchOver).toHaveBeenCalledWith('org-1', ['team-1'])
    expect(screen.getByText('Waiting')).toBeInTheDocument()
  })

  it('refreshes while a team is under way, also after a failed refresh, and then stops', async () => {
    const running = switchTeam({
      status: 'running',
      can_start: false,
      missing_count: 7,
    })
    service.getSwitchOver
      .mockResolvedValueOnce(switchOver([running]))
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(
        switchOver([
          switchTeam({
            is_switched: true,
            status: 'done',
            can_start: false,
            missing_count: 0,
          }),
        ])
      )
    await renderCard()
    expect(screen.getByText('Embedding')).toBeInTheDocument()
    expect(screen.getByTestId('switch-preview')).toHaveTextContent(
      'The switch is running.'
    )
    expect(screen.getByText('3 of 10')).toBeInTheDocument()

    await flush(SWITCH_POLL_INTERVAL_MS)
    // The last known state stays on the page next to the error.
    expect(screen.getByRole('alert')).toBeInTheDocument()
    expect(screen.getByText('3 of 10')).toBeInTheDocument()

    await flush(SWITCH_POLL_INTERVAL_MS)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByText('Switched')).toBeInTheDocument()

    await flush(SWITCH_POLL_INTERVAL_MS * 3)
    expect(service.getSwitchOver).toHaveBeenCalledTimes(3)
  })

  it.each([403, 404])(
    'stops refreshing after a %d, until a start works',
    async status => {
      service.getSwitchOver
        .mockResolvedValueOnce(
          switchOver([
            switchTeam({ status: 'running', can_start: false }),
            switchTeam({ team_id: 'team-2', name: 'Sales' }),
          ])
        )
        .mockRejectedValue(
          new ApiError({
            type: 'about:blank',
            title: 'gone',
            status,
            detail: 'gone',
            code: 'GONE',
            request_id: 'r',
            timestamp: '2026-12-01T00:00:00Z',
          })
        )
      await renderCard()
      await flush(SWITCH_POLL_INTERVAL_MS)
      expect(screen.getByRole('alert')).toBeInTheDocument()
      await flush(SWITCH_POLL_INTERVAL_MS * 3)
      expect(service.getSwitchOver).toHaveBeenCalledTimes(2)

      // A start that works shows the answer was not final after all.
      service.startSwitchOver.mockResolvedValue(
        switchOver([switchTeam({ status: 'pending', can_start: false })])
      )
      fireEvent.click(screen.getByRole('button', { name: 'Switch: Sales' }))
      fireEvent.click(screen.getByRole('button', { name: 'Start' }))
      await flush()
      await flush(SWITCH_POLL_INTERVAL_MS)
      expect(service.getSwitchOver).toHaveBeenCalledTimes(3)
    }
  )

  it('keeps the started state when an older read answers late', async () => {
    let answer: (over: EmbeddingSwitchOver) => void = () => undefined
    service.getSwitchOver
      .mockResolvedValueOnce(
        switchOver([
          switchTeam({ status: 'running', can_start: false }),
          switchTeam({ team_id: 'team-2', name: 'Sales' }),
        ])
      )
      .mockReturnValueOnce(
        new Promise(resolve => {
          answer = resolve
        })
      )
    service.startSwitchOver.mockResolvedValue(
      switchOver([
        switchTeam({
          team_id: 'team-2',
          name: 'Sales',
          status: 'pending',
          can_start: false,
        }),
      ])
    )
    await renderCard()
    await flush(SWITCH_POLL_INTERVAL_MS)
    fireEvent.click(screen.getByRole('button', { name: 'Switch: Sales' }))
    fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    await flush()
    answer(switchOver([switchTeam({ team_id: 'team-2', name: 'Sales' })]))
    await flush()
    expect(screen.getByText('Waiting')).toBeInTheDocument()
  })

  it('stops refreshing when it is closed', async () => {
    service.getSwitchOver.mockResolvedValue(
      switchOver([switchTeam({ status: 'running', can_start: false })])
    )
    const { unmount } = await renderCard()
    unmount()
    await flush(SWITCH_POLL_INTERVAL_MS * 3)
    expect(service.getSwitchOver).toHaveBeenCalledTimes(1)
  })

  it('does not speak of sending documents when none are missing', async () => {
    service.getSwitchOver.mockResolvedValue(
      switchOver([switchTeam({ missing_count: 0 })])
    )
    await renderCard()

    fireEvent.click(screen.getByRole('button', { name: 'Switch: Platform' }))
    expect(screen.getByRole('alertdialog')).toHaveTextContent(
      'Nothing has to be embedded for 1 team.'
    )
  })

  it('reports a refused start and reads the state again', async () => {
    service.getSwitchOver.mockResolvedValue(switchOver([switchTeam()]))
    service.startSwitchOver.mockRejectedValue(new Error('nope'))
    await renderCard()

    fireEvent.click(screen.getByRole('button', { name: 'Switch: Platform' }))
    fireEvent.click(screen.getByRole('button', { name: 'Start' }))
    await flush()

    expect(handleError).toHaveBeenCalledOnce()
    expect(service.getSwitchOver).toHaveBeenCalledTimes(2)
  })
})

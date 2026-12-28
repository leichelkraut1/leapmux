import type { TranscriptHit, TranscriptSearchResult } from '~/lib/transcriptSearch'
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { deferred } from '~/test-support/async'
import { TranscriptSearchDialog } from './TranscriptSearchDialog'

const searchTranscripts = vi.hoisted(() => vi.fn<(ids: readonly string[], query: string, signal: AbortSignal) => Promise<TranscriptSearchResult>>())
vi.mock('~/lib/transcriptSearch', () => ({ searchTranscripts }))
vi.mock('~/stores/workerInfo.store', () => ({
  workerInfoStore: { getName: (id: string) => id === 'w1' ? 'Laptop' : '' },
}))

function hit(agentId: string, workerId = 'w1'): TranscriptHit {
  return {
    workerId,
    agentId,
    agentTitle: `Agent ${agentId}`,
    seq: 7n,
    snippet: `text of ${agentId}`,
    atMs: 1,
  }
}

function result(hits: TranscriptHit[], extra: Partial<TranscriptSearchResult> = {}): TranscriptSearchResult {
  return { hits, failedWorkerIds: [], truncated: false, ...extra }
}

function mount(onlineWorkerIds: string[] = ['w1', 'w2']) {
  const onOpenHit = vi.fn()
  render(() => (
    <TranscriptSearchDialog
      onlineWorkerIds={() => onlineWorkerIds}
      workspaceTitleOf={(_workerId, agentId) => agentId === 'closed-view'
        ? undefined
        : 'Website'}
      onOpenHit={onOpenHit}
      onClose={() => {}}
    />
  ))
  return onOpenHit
}

async function type(value: string) {
  fireEvent.input(screen.getByTestId('transcript-search-input'), { target: { value } })
  await vi.advanceTimersByTimeAsync(300)
}
const status = () => screen.getByTestId('transcript-search-status').textContent

describe('TranscriptSearchDialog', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    searchTranscripts.mockReset()
  })
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
  })

  it('shows the session, the workspace, and the Worker of a match, and opens it', async () => {
    searchTranscripts.mockResolvedValue(result([hit('a1')]))
    const onOpenHit = mount()
    await type('text')
    expect(searchTranscripts).toHaveBeenCalledExactlyOnceWith(['w1', 'w2'], 'text', expect.any(AbortSignal))
    const row = screen.getByTestId('transcript-search-hit')
    expect(row.textContent).toContain('Agent a1')
    expect(row.textContent).toContain('text of a1')
    expect(row.textContent).toContain('Website · Laptop')
    expect(status()).toBe('1 match.')
    fireEvent.click(row)
    expect(onOpenHit).toHaveBeenCalledExactlyOnceWith(hit('a1'))
  })

  it('repeats the same search on Enter', async () => {
    searchTranscripts.mockResolvedValueOnce(result([], { failedWorkerIds: ['w1'] })).mockResolvedValueOnce(result([hit('a1')]))
    mount()
    await type('text')
    fireEvent.keyDown(screen.getByTestId('transcript-search-input'), { key: 'Enter' })
    await vi.advanceTimersByTimeAsync(300)
    expect(searchTranscripts).toHaveBeenCalledTimes(2)
    expect(status()).toBe('1 match.')
  })

  it('names the Worker that failed beside the matches of the others', async () => {
    searchTranscripts.mockResolvedValue(result([hit('a1')], { failedWorkerIds: ['w2'] }))
    mount()
    await type('text')
    expect(status()).toBe('1 match. Could not search w2.')
    expect(screen.getAllByTestId('transcript-search-hit')).toHaveLength(1)
  })

  it('aborts a query that a newer one replaces, and ignores its late answer', async () => {
    const first = deferred<TranscriptSearchResult>()
    searchTranscripts.mockReturnValueOnce(first.promise).mockResolvedValueOnce(result([hit('new')]))
    mount()
    await type('old')
    await type('new')
    expect(searchTranscripts.mock.calls[0]![2].aborted).toBe(true)
    first.resolve(result([hit('old')]))
    await vi.advanceTimersByTimeAsync(0)
    expect(screen.getByTestId('transcript-search-hit').textContent).toContain('Agent new')
  })

  it('aborts the running query when it closes', async () => {
    searchTranscripts.mockReturnValue(new Promise(() => {}))
    mount()
    await type('text')
    cleanup()
    expect(searchTranscripts.mock.calls[0]![2].aborted).toBe(true)
  })

  it('disables a match whose agent has no tab', async () => {
    searchTranscripts.mockResolvedValue(result([hit('closed-view')]))
    mount()
    await type('text')
    expect(screen.getByTestId<HTMLButtonElement>('transcript-search-hit').disabled).toBe(true)
  })

  it('reports that no Worker is online', async () => {
    mount([])
    await type('text')
    expect(status()).toBe('No Worker is online.')
    expect(searchTranscripts).not.toHaveBeenCalled()
  })
})

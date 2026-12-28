import type { Component } from 'solid-js'
import type { TranscriptHit, TranscriptSearchResult } from '~/lib/transcriptSearch'
import { createSignal, For, onCleanup, Show, untrack } from 'solid-js'
import { formatLandmarkTime } from '~/components/chat/timeline/landmarkTime'
import { ClippedText } from '~/components/common/ClippedText'
import { Dialog } from '~/components/common/Dialog'
import { trailingDebounce } from '~/lib/debounce'
import { searchTranscripts } from '~/lib/transcriptSearch'
import { workerInfoStore } from '~/stores/workerInfo.store'
import * as styles from './TranscriptSearchDialog.css'

const SEARCH_DELAY_MS = 300

export interface TranscriptSearchDialogProps {
  onlineWorkerIds: () => readonly string[]
  /** The workspace that holds the tab of an agent, or undefined when the agent has no tab. */
  workspaceTitleOf: (workerId: string, agentId: string) => string | undefined
  onOpenHit: (hit: TranscriptHit) => void
  onClose: () => void
}

function workerName(workerId: string): string {
  return workerInfoStore.getName(workerId) || workerId
}

function describeResult(result: TranscriptSearchResult): string {
  const count = result.hits.length
  const parts = [
    count === 0
      ? 'No matches.'
      : `${count} ${count === 1 ? 'match' : 'matches'}.`,
  ]
  if (result.failedWorkerIds.length > 0)
    parts.push(`Could not search ${result.failedWorkerIds.map(workerName).join(', ')}.`)
  if (result.truncated)
    parts.push('Older matches can be missing.')
  return parts.join(' ')
}

/** Searches the open agent chats on every online Worker, and jumps to a match. */
export const TranscriptSearchDialog: Component<TranscriptSearchDialogProps> = (props) => {
  let inputRef: HTMLInputElement | undefined
  let query = ''
  let controller: AbortController | undefined
  const [status, setStatus] = createSignal('')
  const [hits, setHits] = createSignal<readonly TranscriptHit[]>([])

  const search = trailingDebounce(() => {
    const workerIds = untrack(() => props.onlineWorkerIds())
    if (workerIds.length === 0) {
      setStatus('No Worker is online.')
      return
    }
    const current = new AbortController()
    controller = current
    void searchTranscripts(workerIds, query, current.signal).then((result) => {
      // An abort can land between the answer and this callback.
      if (current.signal.aborted)
        return
      setHits(result.hits)
      setStatus(describeResult(result))
    }, () => {
      // Only an abort rejects, and the query that caused it owns the view.
    })
  }, SEARCH_DELAY_MS)

  const stop = () => {
    search.cancel()
    controller?.abort()
  }
  onCleanup(stop)

  const startSearch = (value: string) => {
    query = value.trim()
    stop()
    setHits([])
    setStatus(query === ''
      ? ''
      : 'Searching…')
    if (query !== '')
      search()
  }

  const handleInput = (value: string) => {
    if (value.trim() !== query)
      startSearch(value)
  }

  return (
    <Dialog
      title="Search Transcripts"
      tall
      wide
      initialFocus={() => inputRef}
      onClose={props.onClose}
      data-testid="transcript-search-dialog"
    >
      <input
        ref={inputRef}
        type="search"
        class={styles.search}
        aria-label="Search text"
        placeholder="Search open agent chats"
        data-testid="transcript-search-input"
        onInput={e => handleInput(e.currentTarget.value)}
        onKeyDown={(e) => {
          // Enter repeats the search, for example after a Worker came back.
          if (e.key === 'Enter' && !e.isComposing)
            startSearch(e.currentTarget.value)
        }}
      />
      <div class={styles.status} role="status" data-testid="transcript-search-status">
        <ClippedText text={status()} />
      </div>
      <ul class={styles.results}>
        <For each={hits()}>
          {(hit) => {
            const workspaceTitle = () => props.workspaceTitleOf(hit.workerId, hit.agentId)
            return (
              <li>
                <button
                  type="button"
                  class={styles.hit}
                  disabled={workspaceTitle() === undefined}
                  data-testid="transcript-search-hit"
                  onClick={() => props.onOpenHit(hit)}
                >
                  <span class={styles.title}>{hit.agentTitle || 'Agent'}</span>
                  <span class={styles.meta}>{formatLandmarkTime(hit.atMs, Date.now())}</span>
                  <span class={styles.wholeRow}>{hit.snippet}</span>
                  <span class={`${styles.meta} ${styles.wholeRow}`}>
                    <Show when={workspaceTitle() !== undefined} fallback="No open tab">
                      {workspaceTitle()}
                    </Show>
                    {` · ${workerName(hit.workerId)}`}
                  </span>
                </button>
              </li>
            )
          }}
        </For>
      </ul>
    </Dialog>
  )
}

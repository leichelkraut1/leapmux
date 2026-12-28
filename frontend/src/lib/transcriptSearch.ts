import type { AgentMessageSearchHit } from '~/generated/proto/leapmux/v1/agent_pb'
import { workerAgent } from '~/api/workerRpc'
import { MessagePageAnchor } from '~/generated/proto/leapmux/v1/agent_pb'
import { createLogger } from '~/lib/logger'

const log = createLogger('transcriptSearch')

/** The Worker stops a search after 30 s, so its own answer arrives first. */
const SEARCH_TIMEOUT_MS = 35_000

export interface TranscriptHit {
  workerId: string
  agentId: string
  agentTitle: string
  seq: bigint
  snippet: string
  /** Epoch milliseconds, or 0 when the Worker states no time. */
  atMs: number
}

export interface TranscriptSearchResult {
  /** The hits of all Workers, with the newest first. */
  hits: TranscriptHit[]
  /** The Workers that gave no answer. */
  failedWorkerIds: string[]
  /** Whether a Worker reached one of its limits, so older matches can be missing. */
  truncated: boolean
}

function toHit(workerId: string, hit: AgentMessageSearchHit): TranscriptHit {
  return {
    workerId,
    agentId: hit.agentId,
    agentTitle: hit.agentTitle,
    seq: hit.seq,
    snippet: hit.snippet,
    atMs: Date.parse(hit.createdAt) || 0,
  }
}

/**
 * Search the open agents of each Worker. One Worker that fails does not fail
 * the search. Rejects only when `signal` aborts, so a caller never shows the
 * result of a query that it replaced.
 */
export async function searchTranscripts(
  workerIds: readonly string[],
  query: string,
  signal: AbortSignal,
): Promise<TranscriptSearchResult> {
  const replies = await Promise.allSettled(workerIds.map(workerId =>
    workerAgent.searchAgentMessages(workerId, { query }, { signal, timeoutMs: SEARCH_TIMEOUT_MS })))
  signal.throwIfAborted()
  const result: TranscriptSearchResult = { hits: [], failedWorkerIds: [], truncated: false }
  replies.forEach((reply, i) => {
    const workerId = workerIds[i]!
    if (reply.status === 'rejected') {
      log.warn('Failed to search the transcripts of a worker', { workerId, err: reply.reason })
      result.failedWorkerIds.push(workerId)
      return
    }
    result.truncated ||= reply.value.truncated
    result.hits.push(...reply.value.hits.map(hit => toHit(workerId, hit)))
  })
  // The sort is stable, so hits of the same time keep the order of their Worker.
  result.hits.sort((a, b) => b.atMs - a.atMs)
  return result
}

/**
 * The ID of the message at a hit, or undefined when the message is gone. A hit
 * holds only the sequence, and the jump to a message needs both.
 */
export async function messageIdOfHit(hit: Pick<TranscriptHit, 'workerId' | 'agentId' | 'seq'>): Promise<string | undefined> {
  const page = await workerAgent.listAgentMessages(hit.workerId, {
    agentId: hit.agentId,
    anchor: MessagePageAnchor.BEFORE,
    cursorSeq: hit.seq + 1n,
    limit: 1,
  })
  return page.messages.find(message => message.seq === hit.seq)?.id
}

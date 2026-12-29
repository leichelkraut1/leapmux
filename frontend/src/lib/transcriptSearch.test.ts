import { create } from '@bufbuild/protobuf'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ListAgentMessagesResponseSchema, SearchAgentMessagesResponseSchema } from '~/generated/proto/leapmux/v1/agent_pb'
import { messageIdOfHit, searchTranscripts } from './transcriptSearch'

const searchAgentMessages = vi.hoisted(() => vi.fn())
const listAgentMessages = vi.hoisted(() => vi.fn())
vi.mock('~/api/workerRpc', () => ({ workerAgent: { searchAgentMessages, listAgentMessages } }))

function reply(hits: Array<{ agentId: string, createdAt: string }>, truncated = false) {
  return create(SearchAgentMessagesResponseSchema, {
    hits: hits.map(hit => ({ ...hit, agentTitle: hit.agentId, seq: 7n, snippet: 'text' })),
    truncated,
  })
}

beforeEach(() => {
  searchAgentMessages.mockReset()
  listAgentMessages.mockReset()
})

describe('searchTranscripts', () => {
  it('merges the hits of all Workers with the newest first', async () => {
    searchAgentMessages.mockImplementation(async (workerId: string) => workerId === 'w1'
      ? reply([
          { agentId: 'a3', createdAt: '2026-01-03T00:00:00Z' },
          { agentId: 'a1', createdAt: '2026-01-01T00:00:00.500Z' },
        ])
      : reply([
          { agentId: 'a2', createdAt: '2026-01-02T00:00:00Z' },
        ], true))
    const result = await searchTranscripts(['w1', 'w2'], 'text', new AbortController().signal)
    expect(result.hits.map(hit => [hit.workerId, hit.agentId])).toEqual([
      ['w1', 'a3'],
      ['w2', 'a2'],
      ['w1', 'a1'],
    ])
    expect(result.truncated).toBe(true)
    expect(result.failedWorkerIds).toEqual([])
  })

  it('keeps the hits of the other Workers when one fails', async () => {
    searchAgentMessages.mockImplementation(async (workerId: string) => {
      if (workerId === 'w1')
        throw new Error('offline')
      return reply([
        { agentId: 'a2', createdAt: '2026-01-02T00:00:00Z' },
      ])
    })
    const result = await searchTranscripts(['w1', 'w2'], 'text', new AbortController().signal)
    expect(result.hits).toHaveLength(1)
    expect(result.failedWorkerIds).toEqual(['w1'])
  })

  it('rejects when the query was replaced', async () => {
    searchAgentMessages.mockResolvedValue(reply([]))
    const controller = new AbortController()
    const result = searchTranscripts(['w1'], 'text', controller.signal)
    controller.abort()
    await expect(result).rejects.toThrow(/abort/i)
  })
})

describe('messageIdOfHit', () => {
  const hit = { workerId: 'w1', agentId: 'a1', seq: 7n }

  it('gives the ID of the message at the sequence', async () => {
    listAgentMessages.mockResolvedValue(create(ListAgentMessagesResponseSchema, {
      messages: [
        { id: 'm7', seq: 7n },
      ],
    }))
    expect(await messageIdOfHit(hit)).toBe('m7')
    expect(listAgentMessages).toHaveBeenCalledWith('w1', expect.objectContaining({ agentId: 'a1', cursorSeq: 8n, limit: 1 }))
  })

  it('gives nothing when an older message is the nearest one', async () => {
    listAgentMessages.mockResolvedValue(create(ListAgentMessagesResponseSchema, {
      messages: [
        { id: 'm6', seq: 6n },
      ],
    }))
    expect(await messageIdOfHit(hit)).toBeUndefined()
  })
})

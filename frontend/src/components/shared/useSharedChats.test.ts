import { create } from '@bufbuild/protobuf'
import { renderHook } from '@solidjs/testing-library'
import { createEffect } from 'solid-js'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { sharingClient } from '~/api/clients'
import { ListMySharedChatsResponseSchema } from '~/generated/proto/leapmux/v1/sharing_pb'
import { SHARED_CHATS_POLL_MS, useSharedChats } from './useSharedChats'

describe('useSharedChats', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('reports an empty list before the last chat leaves it', async () => {
    const answer = (...agentIds: string[]) =>
      create(ListMySharedChatsResponseSchema, { chats: agentIds.map(agentId => ({ agentId, workerId: 'w-1' })) })
    const list = vi.spyOn(sharingClient, 'listMySharedChats').mockResolvedValue(answer('agent-1'))
    const seen: Array<[empty: boolean, count: number]> = []
    renderHook(() => {
      const state = useSharedChats()
      createEffect(() => seen.push([state.empty(), state.chats().length]))
    })
    await vi.advanceTimersByTimeAsync(0)
    expect(seen.at(-1)).toEqual([false, 1])

    seen.length = 0
    list.mockResolvedValue(answer())
    await vi.advanceTimersByTimeAsync(SHARED_CHATS_POLL_MS)
    expect(seen).toEqual([[true, 1], [true, 0]])
  })

  it('reads again on request, one read at a time, and restarts the interval', async () => {
    const answers: Array<() => void> = []
    const list = vi.spyOn(sharingClient, 'listMySharedChats').mockImplementation(() => new Promise((resolve) => {
      answers.push(() => resolve(create(ListMySharedChatsResponseSchema, {})))
    }))
    const { result } = renderHook(() => useSharedChats())
    result.refresh()
    result.refresh()
    expect(list).toHaveBeenCalledTimes(1)

    answers[0]!()
    await vi.advanceTimersByTimeAsync(0)
    expect(list).toHaveBeenCalledTimes(2)
    answers[1]!()
    await vi.advanceTimersByTimeAsync(SHARED_CHATS_POLL_MS - 1)
    expect(list).toHaveBeenCalledTimes(2)

    result.refresh()
    expect(list).toHaveBeenCalledTimes(3)
    answers[2]!()
    await vi.advanceTimersByTimeAsync(SHARED_CHATS_POLL_MS - 1)
    expect(list).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(1)
    expect(list).toHaveBeenCalledTimes(4)
  })
})

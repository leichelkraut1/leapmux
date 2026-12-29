import type { Accessor } from 'solid-js'
import type { SharedChat } from '~/generated/proto/leapmux/v1/sharing_pb'
import { createSignal, onCleanup, onMount } from 'solid-js'
import { sharingClient } from '~/api/clients'
import { createLogger } from '~/lib/logger'

const log = createLogger('sharedChats')

export const SHARED_CHATS_POLL_MS = 15_000

/**
 * Apply a new list without moving a row: known chats keep their order, and new ones go last.
 * Returns `current` itself when nothing changed.
 */
export function mergeSharedChats(current: readonly SharedChat[], next: readonly SharedChat[]): readonly SharedChat[] {
  const byId = new Map(next.map(chat => [chat.agentId, chat]))
  const known = new Set(current.map(chat => chat.agentId))
  const merged = [
    ...current.flatMap(chat => byId.get(chat.agentId) ?? []),
    ...[...byId.values()].filter(chat => !known.has(chat.agentId)),
  ]
  const same = merged.length === current.length && merged.every((chat, i) =>
    chat.agentId === current[i]!.agentId
    && chat.workerId === current[i]!.workerId
    && chat.workerOnline === current[i]!.workerOnline)
  return same
    ? current
    : merged
}

export interface SharedChatsState {
  chats: Accessor<readonly SharedChat[]>
  /**
   * Whether no chat is shared. It turns true in an update of its own, before `chats` empties, so the
   * composer unmounts while its props are still current. Removing both in one update throws in Solid.
   */
  empty: Accessor<boolean>
  /** Whether the Hub answered at least once. */
  loaded: Accessor<boolean>
  /** Whether the last read failed. The list then keeps its last answer. */
  failed: Accessor<boolean>
  /** Read the list now. A call during a read starts one more read after it. */
  refresh: () => void
}

/** Read the chats shared with the signed-in person, again every 15 seconds. */
export function useSharedChats(): SharedChatsState {
  const [chats, setChats] = createSignal<readonly SharedChat[]>([])
  const [empty, setEmpty] = createSignal(true)
  const [loaded, setLoaded] = createSignal(false)
  const [failed, setFailed] = createSignal(false)
  const abort = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  let reading = false
  let readAgain = false

  const poll = async () => {
    reading = true
    readAgain = false
    try {
      const response = await sharingClient.listMySharedChats({}, { signal: abort.signal })
      if (abort.signal.aborted)
        return
      if (response.chats.length === 0)
        setEmpty(true)
      setChats(current => mergeSharedChats(current, response.chats))
      setEmpty(response.chats.length === 0)
      setLoaded(true)
      setFailed(false)
    }
    catch (error) {
      if (abort.signal.aborted)
        return
      log.warn('Could not read the shared chats', { error })
      setFailed(true)
    }
    reading = false
    if (readAgain)
      void poll()
    else
      timer = setTimeout(() => void poll(), SHARED_CHATS_POLL_MS)
  }

  const refresh = () => {
    // The answer of a read in flight can be older than the reason to ask again.
    if (reading) {
      readAgain = true
      return
    }
    clearTimeout(timer)
    void poll()
  }

  onMount(() => void poll())
  onCleanup(() => {
    abort.abort()
    clearTimeout(timer)
  })
  return { chats, empty, loaded, failed, refresh }
}

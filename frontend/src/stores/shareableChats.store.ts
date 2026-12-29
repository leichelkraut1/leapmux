import type { Tab } from './tab.types'
import { createEffect, onCleanup } from 'solid-js'
import { createStore, reconcile } from 'solid-js/store'
import { isSubagentTab } from './tab.helpers'
import { isAgentTab } from './tab.types'

/** One open chat that an administrator can share, as People & Sharing lists it. */
export interface ShareableChat {
  agentId: string
  workerId: string
  title: string
  workerName: string
  workspaceId: string
  workspaceTitle: string
}

/** Titles come from the Worker, so an offline PC gives none. */
const OFFLINE_CHAT_TITLE = 'Chat on an offline PC'

interface ShareableChatsState {
  /** False until the open tabs are known. An empty list means nothing before that. */
  ready: boolean
  chats: ShareableChat[]
}

const [state, setState] = createStore<ShareableChatsState>({ ready: false, chats: [] })
let shareTarget: string | null = null

/** The open chats, in workspace order. Reactive. `AppShell` fills it. */
export const shareableChats = state

/** Whether a tab is a chat of its own. A subagent is shared with its root chat. */
export function isShareableTab(tab: Tab): boolean {
  return isAgentTab(tab) && !isSubagentTab(tab) && Boolean(tab.workerId)
}

export function setShareableChats(chats: ShareableChat[]): void {
  setState('chats', reconcile(chats, { key: 'agentId' }))
  setState('ready', true)
}

export function clearShareableChats(): void {
  shareTarget = null
  setState({ ready: false, chats: [] })
}

/** Ask the next People & Sharing page that opens to show this chat alone. */
export function requestShareTarget(agentId: string): void {
  shareTarget = agentId
}

/** The requested chat. Each request is answered once. */
export function takeShareTarget(): string | null {
  const target = shareTarget
  shareTarget = null
  return target
}

export interface ShareableChatsSource {
  /** Whether the account can share chats and its tabs are loaded. */
  ready: () => boolean
  workspaces: () => readonly { id: string, title: string }[]
  isArchived: (workspaceId: string) => boolean
  tabsFor: (workspaceId: string) => readonly Tab[]
  isWorkerOnline: (workerId: string) => boolean
  workerName: (workerId: string) => string
}

/**
 * Keep the list in step with the open tabs. A source that is not ready leaves
 * the last list alone, so a reconnect does not empty an open page.
 */
export function syncShareableChats(source: ShareableChatsSource): void {
  createEffect(() => {
    if (!source.ready())
      return
    setShareableChats(source.workspaces()
      .filter(workspace => !source.isArchived(workspace.id))
      .flatMap(workspace => source.tabsFor(workspace.id)
        .filter(isShareableTab)
        .map((tab) => {
          const workerId = tab.workerId ?? ''
          return {
            agentId: tab.id,
            workerId,
            title: tab.title || tab.cachedTitle || (source.isWorkerOnline(workerId)
              ? 'Agent'
              : OFFLINE_CHAT_TITLE),
            workerName: source.workerName(workerId) || workerId,
            workspaceId: workspace.id,
            workspaceTitle: workspace.title,
          }
        })))
  })
  onCleanup(clearShareableChats)
}

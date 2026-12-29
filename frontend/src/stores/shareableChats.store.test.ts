import type { Tab } from './tab.types'
import { createSignal } from 'solid-js'
import { afterEach, describe, expect, it } from 'vitest'
import { TabType } from '~/generated/proto/leapmux/v1/common_pb'
import { inRoot } from '~/test-support/async'
import { clearShareableChats, isShareableTab, requestShareTarget, shareableChats, syncShareableChats, takeShareTarget } from './shareableChats.store'

function chat(id: string, extra: Partial<Tab> = {}): Tab {
  return {
    type: TabType.AGENT,
    id,
    workerId: 'laptop',
    workspaceId: 'ws',
    title: id,
    ...extra,
  } as Tab
}

afterEach(clearShareableChats)

describe('isShareableTab', () => {
  it('accepts a root chat alone', () => {
    expect(isShareableTab(chat('root'))).toBe(true)
    expect(isShareableTab(chat('child-tab', { parentTabId: 'root' }))).toBe(true)
    expect(isShareableTab(chat('subagent', { nativeRootAgentId: 'root' }))).toBe(false)
    expect(isShareableTab(chat('spawned', { parentAgentId: 'root' } as Partial<Tab>))).toBe(false)
    expect(isShareableTab(chat('no-worker', { workerId: '' }))).toBe(false)
    expect(isShareableTab(chat('shell', { type: TabType.TERMINAL }))).toBe(false)
  })
})

describe('syncShareableChats', () => {
  it('lists the root chats of live workspaces, and keeps the list while not ready', () => inRoot(async () => {
    const [ready, setReady] = createSignal(false)
    const [tabs, setTabs] = createSignal<Record<string, Tab[]>>({
      ws: [chat('a'), chat('sub', { nativeRootAgentId: 'a' }), chat('b', { title: undefined, workerId: 'desktop' })],
      old: [chat('archived')],
    })
    syncShareableChats({
      ready,
      workspaces: () => [{ id: 'ws', title: 'Workspace A' }, { id: 'old', title: 'Old' }],
      isArchived: id => id === 'old',
      tabsFor: id => tabs()[id] ?? [],
      isWorkerOnline: id => id === 'laptop',
      workerName: id => id === 'laptop'
        ? 'Laptop'
        : '',
    })
    await Promise.resolve()
    expect(shareableChats.ready).toBe(false)

    setReady(true)
    expect(shareableChats.ready).toBe(true)
    expect(shareableChats.chats).toEqual([
      {
        agentId: 'a',
        workerId: 'laptop',
        title: 'a',
        workerName: 'Laptop',
        workspaceId: 'ws',
        workspaceTitle: 'Workspace A',
      },
      {
        agentId: 'b',
        workerId: 'desktop',
        title: 'Chat on an offline PC',
        workerName: 'desktop',
        workspaceId: 'ws',
        workspaceTitle: 'Workspace A',
      },
    ])

    setReady(false)
    setTabs({})
    expect(shareableChats.chats).toHaveLength(2)
  }))
})

describe('the share target', () => {
  it('is answered once', () => {
    requestShareTarget('a')
    expect(takeShareTarget()).toBe('a')
    expect(takeShareTarget()).toBeNull()
  })
})

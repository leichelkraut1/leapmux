import type { DescMethodUnary, Message } from '@bufbuild/protobuf'
import type { WorkerPrivateEvent } from '~/generated/proto/leapmux/v1/worker_private_pb'
import { create } from '@bufbuild/protobuf'
import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { sharingClient } from '~/api/clients'
import { channelManager } from '~/api/workerRpc'
import * as toasts from '~/components/common/Toast'
import { AgentInfoSchema, AgentProvider, AgentStatus, AnswerControlRequestSchema, ControlResponseState, ListAgentsResponseSchema, PermissionPresetKind } from '~/generated/proto/leapmux/v1/agent_pb'
import { ListMySharedChatsResponseSchema, SharedChatSchema } from '~/generated/proto/leapmux/v1/sharing_pb'
import { WorkerPrivateEventSchema } from '~/generated/proto/leapmux/v1/worker_private_pb'
import { getLayoutBridge, setLayoutBridge } from '~/lib/layout'
import { takeSharedAccessEnded } from '~/lib/sharedAccessEnded'
import { getEditorRef } from '~/stores/editorRef.store'
import { workerInfoStore } from '~/stores/workerInfo.store'
import { settle } from '~/test-support/async'
import { stubMatchMedia } from '~/test-support/matchMediaStub'
import { useTestStorage } from '~/test-support/persistentStorage'
import { withPreferences } from '~/test-support/preferencesProvider'
import { installControllableResizeObserver } from '~/test-support/resizeObserverStub'
import { TEST_ACCOUNT, TEST_USER_ID } from '~/test-support/testAccount'
import { SharedShell } from './SharedShell'
import { SHARED_CHATS_POLL_MS } from './useSharedChats'

/** What the Hub accepts from a guest, beside its public procedures. */
const HUB_ALLOWED = new Set([
  'AuthService/GetCurrentUser',
  'AuthService/Logout',
  'AuthService/GetSystemInfo',
  'AuthService/GetOAuthProviders',
  'ChannelService/GetWorkerHandshakeParams',
  'ChannelService/OpenChannel',
  'ChannelService/CloseChannel',
  'SharingService/ListMySharedChats',
  'UserService/ListUserSettings',
  'UserService/UpdateUserSetting',
  'SystemService/GetTimeouts',
])

/** What a Worker accepts from a guest. */
const WORKER_ALLOWED = new Set([
  ...[
    'ListAgents',
    'ListAgentMessages',
    'GetAgentMessages',
    'ReconcileAgentMessages',
    'GetAgentSpanMessages',
    'ListLandmarks',
    'GetAgentReadPosition',
    'ListControlRequests',
    'InterruptAgent',
    'RetryAgentTurn',
    'RecordControlResponse',
    'RespondAgentStartupPrompt',
    'ApproveAutoReviewDenial',
    'AnswerControl',
    'AnswerControlGroup',
  ].map(name => `WorkerAgentService/${name}`),
  ...[
    'ListAgentInputQueue',
    'GetQueuedAgentInput',
    'BeginQueuedAgentInputEdit',
    'CancelQueuedAgentInputEdit',
    'DeleteQueuedAgentInput',
    'SteerQueuedAgentInput',
    'RetryQueuedAgentInput',
    'MoveQueuedAgentInput',
    'PreemptQueuedAgentInput',
    'SetAgentInputQueuePaused',
    'EnqueueAgentInput',
    'UpdateQueuedAgentInput',
  ].map(name => `WorkerAgentInputService/${name}`),
  'WorkerWatchService/WatchEvents',
  'WorkerPrivateService/WatchWorkerPrivateEvents',
  'WorkerSystemService/Ping',
])

const session = vi.hoisted(() => ({ asks: false, signedIn: true, run: vi.fn(async () => false), options: vi.fn() }))
vi.mock('~/hooks/useLogOut', () => ({ useLogOut: (options: unknown) => {
  session.options(options)
  return { run: session.run, asks: () => session.asks }
} }))
vi.mock('@solidjs/router', async importOriginal => ({
  ...await importOriginal<typeof import('@solidjs/router')>(),
  useNavigate: () => vi.fn(),
}))
vi.mock('~/context/AuthContext', async importOriginal => ({
  ...await importOriginal<typeof import('~/context/AuthContext')>(),
  useAuth: () => ({
    user: () => session.signedIn
      ? { id: TEST_USER_ID, sharedOnly: true, email: 'guest@example.com' }
      : null,
    isAuthenticated: () => true,
    hubUserId: () => TEST_USER_ID,
    storageAccount: () => TEST_ACCOUNT,
    onAccountEnd: () => () => {},
    workerTrustScope: () => ({ userId: TEST_USER_ID, storageAccount: TEST_ACCOUNT, signal: new AbortController().signal }),
  }),
}))

useTestStorage()
beforeAll(() => {
  installControllableResizeObserver()
})

interface Call { procedure: string, request: Record<string, unknown> }
const workerCalls: Call[] = []
const hubCalls: string[] = []
const titles: Record<string, string> = {}
type PrivateListener = (event: WorkerPrivateEvent) => void
let privateListeners: PrivateListener[] = []
let endStream: Array<() => void> = []
let list = vi.spyOn(sharingClient, 'listMySharedChats')

function chat(agentId: string, workerId = 'w-1', workerOnline = true) {
  return create(SharedChatSchema, { agentId, workerId, workerOnline })
}
const answer = (...chats: ReturnType<typeof chat>[]) => create(ListMySharedChatsResponseSchema, { chats })

const shortName = (typeName: string, method: string) => `${typeName.split('.').at(-1)}/${method}`

function agent(id: string) {
  return create(AgentInfoSchema, {
    id,
    workerId: 'w-1',
    title: titles[id] ?? '',
    agentProvider: AgentProvider.CLAUDE_CODE,
    status: AgentStatus.ACTIVE,
    acceptsMessages: true,
    workingDir: '/work',
    optionGroups: [
      { id: 'permissionMode', label: 'Mode', currentValue: 'default', options: [{ id: 'default', name: 'Default' }, { id: 'auto', name: 'Auto' }], order: 2 },
      { id: 'model', label: 'Model', currentValue: 'a', options: [{ id: 'a', name: 'A' }, { id: 'b', name: 'B' }], order: 1 },
    ],
  })
}

function reply(method: DescMethodUnary, request: Record<string, unknown>): Message {
  if (method.name === 'ListAgents')
    return create(ListAgentsResponseSchema, { agents: (request.tabIds as string[]).map(agent) })
  return create(method.output)
}

function pushPrivate(update: NonNullable<Parameters<typeof create<typeof WorkerPrivateEventSchema>>[1]>) {
  for (const listener of privateListeners)
    listener(create(WorkerPrivateEventSchema, update))
}

function bootstrap(...agentIds: string[]) {
  for (const agentId of agentIds) {
    pushPrivate({
      payload: {
        case: 'stateUpdate',
        value: {
          update: {
            case: 'agentState',
            value: {
              agentId,
              title: titles[agentId] ?? '',
              provider: AgentProvider.CLAUDE_CODE,
              status: AgentStatus.ACTIVE,
              acceptsMessages: true,
              workingDir: '/work',
              permissionPresets: [{ kind: PermissionPresetKind.SMART, options: { permissionMode: 'auto' } }],
            },
          },
        },
      },
    })
  }
  pushPrivate({
    payload: { case: 'stateUpdate', value: { update: { case: 'bootstrapComplete', value: { workerBootId: 'boot-1' } } } },
  })
}

const rows = () => screen.queryAllByTestId('shared-chat-row')
const rowTexts = () => rows().map(row => row.textContent)

async function nextPoll() {
  await vi.advanceTimersByTimeAsync(SHARED_CHATS_POLL_MS)
  await settle()
}

function mount() {
  return render(withPreferences(() => <SharedShell />))
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true })
  setLayoutBridge(null)
  session.signedIn = true
  takeSharedAccessEnded()
  workerCalls.length = 0
  hubCalls.length = 0
  privateListeners = []
  endStream = []
  for (const key of Object.keys(titles))
    delete titles[key]
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = input instanceof Request
      ? input.url
      : String(input)
    const [service, method] = url.split('/').slice(-2)
    hubCalls.push(shortName(service!, method!))
    throw new TypeError('no Hub in this test')
  }))
  list = vi.spyOn(sharingClient, 'listMySharedChats').mockResolvedValue(answer())
  vi.spyOn(channelManager, 'getOrOpenChannel').mockImplementation(async workerId => `channel-${workerId}`)
  vi.spyOn(channelManager, 'callWorker').mockImplementation(async (_workerId, method, request) => {
    const plain = request as Record<string, unknown>
    workerCalls.push({ procedure: shortName(method.parent.typeName, method.name), request: plain })
    return reply(method as never, plain) as never
  })
  vi.spyOn(channelManager, 'call').mockImplementation(async (_channelId, procedure) => {
    workerCalls.push({ procedure: procedure.split('/').map((part, i) => i === 0
      ? part.split('.').at(-1)
      : part).join('/'), request: {} })
    return new Uint8Array()
  })
  vi.spyOn(channelManager, 'stream').mockImplementation((_channelId, method, request) => {
    workerCalls.push({ procedure: shortName(method.parent.typeName, method.name), request: request as unknown as Record<string, unknown> })
    return {
      requestId: 1,
      onMessage: (listener: PrivateListener) => {
        if (method.name !== 'WatchWorkerPrivateEvents')
          return
        privateListeners.push(listener)
        queueMicrotask(() => bootstrap(...Object.keys(titles)))
      },
      onError: () => {},
      onEnd: (listener: () => void) => {
        endStream.push(listener)
      },
      send: () => {},
      cancel: () => {},
    } as never
  })
})

afterEach(() => {
  // Every test proves it: nothing outside the two lists of a guest was asked.
  expect(workerCalls.map(call => call.procedure).filter(name => !WORKER_ALLOWED.has(name))).toEqual([])
  expect(hubCalls.filter(name => !HUB_ALLOWED.has(name))).toEqual([])
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('sharedShell', () => {
  it('runs without a layout bridge and shows a shared chat with its composer', async () => {
    titles['agent-1'] = 'Line 4 report'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()

    await waitFor(() => expect(rowTexts()).toEqual(['Line 4 report']))
    expect(await screen.findByTestId('send-button')).toBeInTheDocument()
    expect(getLayoutBridge()).toBeNull()
    // The live chat stream needs the tab on screen.
    await waitFor(() => expect(workerCalls.map(call => call.procedure)).toContain('WorkerWatchService/WatchEvents'))
  })

  it('says so when no chat is shared', async () => {
    mount()
    expect(await screen.findByText('Nothing is shared with guest@example.com yet. New chats appear here by themselves.')).toBeInTheDocument()
    expect(rows()).toEqual([])
    expect(workerCalls).toEqual([])
  })

  it('adds a chat below the others and removes one on a poll', async () => {
    list.mockResolvedValue(answer(chat('agent-1'), chat('agent-2')))
    titles['agent-1'] = 'One'
    titles['agent-2'] = 'Two'
    titles['agent-3'] = 'Three'
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One', 'Two']))
    const second = rows()[1]

    list.mockResolvedValue(answer(chat('agent-3'), chat('agent-2'), chat('agent-1')))
    await nextPoll()
    await waitFor(() => expect(rowTexts()).toEqual(['One', 'Two', 'Three']))
    expect(rows()[1]).toBe(second)

    list.mockResolvedValue(answer(chat('agent-2'), chat('agent-3')))
    await nextPoll()
    await waitFor(() => expect(rowTexts()).toEqual(['Two', 'Three']))
    expect(rows()[0]).toBe(second)
    // The place of the first chat stays, so the rows beneath it do not move.
    expect([...screen.getByTestId('shared-chat-list').children].map(row => row.textContent))
      .toEqual(['No longer shared', 'Two', 'Three'])

    list.mockResolvedValue(answer())
    await nextPoll()
    expect(await screen.findByText('Nothing is shared with guest@example.com yet. New chats appear here by themselves.')).toBeInTheDocument()
    expect(screen.getByTestId('shared-chat').inert).toBe(true)
    // The list still works after it was empty.
    list.mockResolvedValue(answer(chat('agent-1')))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(1))
    expect(screen.getByTestId('shared-chat').inert).toBe(false)
  })

  it('empties the list of an offline PC after a failed poll and fills it again', async () => {
    vi.mocked(channelManager.getOrOpenChannel).mockRejectedValue(new Error('worker offline'))
    vi.mocked(channelManager.callWorker).mockRejectedValue(new Error('worker offline'))
    const offline = (n: number) => chat(`agent-${n}`, `w-${n}`, false)
    list.mockResolvedValue(answer(offline(1), offline(2)))
    mount()
    await waitFor(() => expect(rows()).toHaveLength(2))
    expect(await screen.findByTestId('send-button')).toBeInTheDocument()
    list.mockResolvedValue(answer(chat('agent-1', 'w-1'), offline(2), offline(3)))
    await nextPoll()
    list.mockRejectedValue(new Error('offline'))
    await nextPoll()
    list.mockResolvedValue(answer(offline(1)))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(1))

    list.mockResolvedValue(answer())
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(0))
    expect(screen.queryByTestId('send-button')).toBeNull()
    list.mockResolvedValue(answer(offline(1), offline(2)))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(2))
    expect(await screen.findByTestId('send-button')).toBeInTheDocument()
  })

  it('names a chat again after it was shared a second time', async () => {
    titles['agent-1'] = 'One'
    titles['agent-2'] = 'Two'
    vi.spyOn(channelManager, 'closeChannel').mockImplementation(async () => {
      const ended = endStream
      endStream = []
      privateListeners = []
      for (const end of ended)
        end()
    })
    list.mockResolvedValue(answer(chat('agent-1'), chat('agent-2')))
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One', 'Two']))
    list.mockResolvedValue(answer(chat('agent-1')))
    await nextPoll()
    await waitFor(() => expect(rowTexts()).toEqual(['One']))
    list.mockResolvedValue(answer(chat('agent-1'), chat('agent-2')))
    await nextPoll()
    await waitFor(() => expect(rowTexts()).toEqual(['One', 'Two']))
  })

  // The Hub closes no channel when a workspace leaves the archive, so the open one lacks the chat.
  it('opens a new channel when a chat appears on a PC that already has one', async () => {
    const close = vi.spyOn(channelManager, 'closeChannel').mockResolvedValue()
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(rows()).toHaveLength(1))
    list.mockResolvedValue(answer(chat('agent-1'), chat('agent-9', 'w-2')))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(2))
    expect(close).not.toHaveBeenCalled()

    list.mockResolvedValue(answer(chat('agent-1'), chat('agent-9', 'w-2'), chat('agent-2')))
    await nextPoll()
    await waitFor(() => expect(close).toHaveBeenCalledExactlyOnceWith('channel-w-1'))
  })

  it('reads the list at once when a channel ends, so a chat taken away reports no outage', async () => {
    const toast = vi.spyOn(toasts, 'showWarnToastWithLoggedCause')
    titles['agent-1'] = 'One'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One']))
    await settle()
    const reads = list.mock.calls.length

    list.mockResolvedValue(answer())
    vi.mocked(channelManager.getOrOpenChannel).mockRejectedValue(new Error('worker not found'))
    for (const end of endStream.splice(0))
      end()
    await settle()
    expect(list).toHaveBeenCalledTimes(reads + 1)
    expect(rows()).toEqual([])
    // Longer than the two quiet reconnects, and shorter than the interval of the list.
    await vi.advanceTimersByTimeAsync(10_000)
    expect(toast).not.toHaveBeenCalled()
  })

  it('says that the open chat was taken away, and takes the caret out of the composer', async () => {
    const toast = vi.spyOn(toasts, 'showWarnToast')
    list.mockResolvedValue(answer(chat('agent-1'), chat('agent-2', 'w-2')))
    mount()
    await waitFor(() => expect(rows()).toHaveLength(2))
    fireEvent.click(rows()[0]!)
    await waitFor(() => expect(getEditorRef('agent-1')?.writable()).toBe(true))
    getEditorRef('agent-1')!.focus()
    expect(document.body).not.toHaveFocus()

    list.mockResolvedValue(answer(chat('agent-2', 'w-2')))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(1))
    expect(toast).toHaveBeenCalledExactlyOnceWith('This chat is no longer shared with you.')
    expect(document.body).toHaveFocus()

    // A chat that was not open leaves without a word.
    list.mockResolvedValue(answer(chat('agent-2', 'w-2'), chat('agent-1')))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(2))
    list.mockResolvedValue(answer(chat('agent-2', 'w-2')))
    await nextPoll()
    await waitFor(() => expect(rows()).toHaveLength(1))
    expect(toast).toHaveBeenCalledOnce()
  })

  it('keeps the list when a poll fails', async () => {
    titles['agent-1'] = 'One'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One']))
    list.mockRejectedValue(new Error('offline'))
    await nextPoll()
    expect(rowTexts()).toEqual(['One'])
  })

  it('names a chat on an offline PC and keeps its row when the PC returns', async () => {
    vi.mocked(channelManager.getOrOpenChannel).mockRejectedValue(new Error('worker offline'))
    vi.mocked(channelManager.callWorker).mockRejectedValue(new Error('worker offline'))
    list.mockResolvedValue(answer(chat('agent-1', 'w-1', false)))
    mount()
    await waitFor(() => expect(rows()).toHaveLength(1))
    const row = rows()[0]!
    expect(row).toHaveTextContent('Chat on an offline PC')
    expect(row).toHaveTextContent('Offline')
    const className = row.className

    list.mockResolvedValue(answer(chat('agent-1')))
    await nextPoll()
    await waitFor(() => expect(row).not.toHaveTextContent('Offline'))
    expect(rows()[0]).toBe(row)
    expect(row.className).toBe(className)
    expect(row.children).toHaveLength(2)
  })

  it('sends a message and offers no schedule or settings', async () => {
    titles['agent-1'] = 'One'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(getEditorRef('agent-1')?.writable()).toBe(true))
    getEditorRef('agent-1')!.insert('Hello')
    const send = await screen.findByTestId('send-button')
    await waitFor(() => expect(send).toBeEnabled())
    fireEvent.click(send)

    await waitFor(() => expect(workerCalls.map(call => call.procedure)).toContain('WorkerAgentInputService/EnqueueAgentInput'))
    const { request } = workerCalls.find(call => call.procedure.endsWith('/EnqueueAgentInput'))!
    expect(request).toMatchObject({ agentId: 'agent-1' })
    expect(request.scheduledAt ?? '').toBe('')
    expect(screen.queryByTestId('schedule-send-trigger')).toBeNull()
    expect(screen.getByTestId('composer-plus-popover')).not.toHaveTextContent('Model')
  })

  it('approves a plan without a permission mode', async () => {
    titles['agent-1'] = 'One'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One']))
    pushPrivate({
      payload: {
        case: 'stateUpdate',
        value: {
          update: {
            case: 'agentControls',
            value: {
              agentId: 'agent-1',
              requests: [{
                requestId: 'plan-1',
                claimToken: 'token-1',
                responseState: ControlResponseState.READY,
                payload: new TextEncoder().encode('{}'),
                agentProvider: AgentProvider.CLAUDE_CODE,
                prompt: { kind: { case: 'plan', value: { text: 'The plan' } } },
              }],
            },
          },
        },
      },
    })
    fireEvent.click(await screen.findByTestId('plan-approve-btn'))

    await waitFor(() => expect(workerCalls.map(call => call.procedure)).toContain('WorkerAgentService/AnswerControl'))
    const { request } = workerCalls.find(call => call.procedure.endsWith('/AnswerControl'))!
    const sent = create(AnswerControlRequestSchema, request)
    expect(sent.nativeResponse).toBeUndefined()
    expect(sent.decision?.kind.case).toBe('plan')
    expect(sent.decision?.kind.value).toMatchObject({ permissionMode: '' })
  })

  it('does not ask a restarted Worker for its system information', async () => {
    const fetchInfo = vi.spyOn(workerInfoStore, 'fetchWorkerInfo')
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(privateListeners).toHaveLength(1))
    await settle()
    pushPrivate({
      payload: { case: 'stateUpdate', value: { update: { case: 'bootstrapComplete', value: { workerBootId: 'boot-2' } } } },
    })
    expect(fetchInfo).not.toHaveBeenCalled()
  })

  it('offers About and Log Out and nothing else', async () => {
    mount()
    await screen.findByText('Nothing is shared with guest@example.com yet. New chats appear here by themselves.')
    const items = [...screen.getByTestId('shared-menu').querySelectorAll('[role="menuitem"]')]
    expect(items.map(item => item.textContent)).toEqual(['About…', 'Log Out'])
    fireEvent.click(items[1]!)
    expect(session.run).toHaveBeenCalledOnce()
    // The account is text, and a guest gets no question about local data.
    expect(screen.getByTestId('shared-account-email')).toHaveTextContent('guest@example.com')
    expect(session.options).toHaveBeenCalledWith({ dataAtLogOut: 'keep' })
  })

  it('marks a session that ended without Log Out', () => {
    const { unmount } = mount()
    session.signedIn = false
    unmount()
    expect(takeSharedAccessEnded()).toBe(true)
  })

  it('marks nothing after Log Out', async () => {
    const { unmount } = mount()
    session.run.mockImplementationOnce(async () => {
      session.signedIn = false
      unmount()
      return true
    })
    fireEvent.click(screen.getByRole('menuitem', { name: 'Log Out', hidden: true }))
    await settle()
    expect(session.run).toHaveBeenCalled()
    expect(takeSharedAccessEnded()).toBe(false)
  })

  it('keeps the title of a chat after a reload while its PC is offline', async () => {
    titles['agent-1'] = 'Line 4 report'
    list.mockResolvedValue(answer(chat('agent-1')))
    const first = mount()
    await waitFor(() => expect(rowTexts()).toEqual(['Line 4 report']))
    await settle()
    first.unmount()

    vi.mocked(channelManager.getOrOpenChannel).mockRejectedValue(new Error('worker offline'))
    vi.mocked(channelManager.callWorker).mockRejectedValue(new Error('worker offline'))
    list.mockResolvedValue(answer(chat('agent-1', 'w-1', false)))
    mount()
    await waitFor(() => expect(rows()).toHaveLength(1))
    expect(rows()[0]).toHaveTextContent('Line 4 report')
    expect(rows()[0]).toHaveTextContent('Offline')
  })

  it('holds back a startup prompt on a phone until its chat is open', async () => {
    stubMatchMedia(() => true)
    titles['agent-1'] = 'One'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One']))
    pushPrivate({
      payload: { case: 'stateUpdate', value: { update: { case: 'agentState', value: {
        agentId: 'agent-1',
        title: 'One',
        provider: AgentProvider.CLAUDE_CODE,
        status: AgentStatus.STARTING,
        workingDir: '/work',
        startupPrompt: { promptId: 'p-1', title: 'Allow access' },
      } } } },
    })
    await settle()
    expect(document.querySelector('dialog')).toBeNull()
    fireEvent.click(rows()[0]!)
    await waitFor(() => expect(document.querySelector('dialog')).not.toBeNull())
  })

  it('opens a chat in place of the list on a phone, with the header controls left in place', async () => {
    stubMatchMedia(() => true)
    titles['agent-1'] = 'One'
    list.mockResolvedValue(answer(chat('agent-1')))
    mount()
    await waitFor(() => expect(rowTexts()).toEqual(['One']))
    const back = screen.getByTestId('shared-back')
    const header = back.closest('header')!
    const controls = [...header.querySelectorAll('button')]
    const chatPane = screen.getByTestId('shared-chat')
    expect(screen.getByTestId('shared-title')).toHaveTextContent('Shared with Me')
    expect(chatPane.inert).toBe(true)

    fireEvent.click(rows()[0]!)
    expect(screen.getByTestId('shared-title')).toHaveTextContent('One')
    expect(chatPane.inert).toBe(false)
    expect([...header.querySelectorAll('button')]).toEqual(controls)

    fireEvent.click(back)
    expect(screen.getByTestId('shared-title')).toHaveTextContent('Shared with Me')

    // A chat that is no longer shared returns the phone to the list.
    fireEvent.click(rows()[0]!)
    list.mockResolvedValue(answer())
    await nextPoll()
    await waitFor(() => expect(screen.getByTestId('shared-title')).toHaveTextContent('Shared with Me'))
    expect([...header.querySelectorAll('button')]).toEqual(controls)
  })
})

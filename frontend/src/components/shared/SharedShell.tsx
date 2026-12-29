import type { Component } from 'solid-js'
import type { EditorFocusRequest } from '~/components/chat/markdownEditor/MarkdownEditor'
import type { AgentRestart } from '~/components/shell/agentRestart'
import type { KeyPinConfirmState } from '~/components/shell/AppShellDialogs'
import type { TabCreationCoordinator } from '~/components/shell/useTabCreation'
import type { LinkConfirmState, UntrustedLinkTrustAction } from '~/hooks/createLinkConfirm'
import type { SavedViewportScroll } from '~/stores/chatTypes'
import { create } from '@bufbuild/protobuf'
import { useNavigate } from '@solidjs/router'
import ChevronLeft from 'lucide-solid/icons/chevron-left'
import Menu from 'lucide-solid/icons/menu'
import { createEffect, createMemo, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js'
import { workspaceBootstrapTimeoutMs } from '~/api/transport'
import { channelManager, setConfirmKeyPin } from '~/api/workerRpc'
import { createAgentComposerActionStateStore } from '~/components/chat/agentComposerActionState'
import { ChatDropZone } from '~/components/chat/ChatDropZone'
import { createLandmarkLabelCache } from '~/components/chat/timeline/landmarkLabels'
import { ClippedText } from '~/components/common/ClippedText'
import { ContextSelectionComposer } from '~/components/common/ContextSelectionActions'
import { DropdownMenu } from '~/components/common/DropdownMenu'
import { IconButton } from '~/components/common/IconButton'
import { KeyPinMismatchDialog } from '~/components/common/KeyPinMismatchDialog'
import { showStickyWarnToast, showWarnToast } from '~/components/common/Toast'
import { UntrustedLinkConfirmProvider } from '~/components/common/untrustedLinkConfirm'
import { UntrustedLinkDialog } from '~/components/common/UntrustedLinkDialog'
import { mobileTilePaneSlot } from '~/components/shell/AppShell.css'
import { createMobileOverlayState } from '~/components/shell/MobileLayout'
import { mruAgentEditorDeps } from '~/components/shell/mruAgentEditorDeps'
import { forgetRetiredAgents } from '~/components/shell/retiredTabCleanup'
import { createTileRenderer } from '~/components/shell/TileRenderer'
import { useAgentOperations } from '~/components/shell/useAgentOperations'
import { AppAboutMenuItem } from '~/components/shell/UserMenuItems'
import { useTabHydrators } from '~/components/shell/useTabHydrators'
import { useTerminalOperations } from '~/components/shell/useTerminalOperations'
import { useWorkerPrivateStreams } from '~/components/shell/useWorkerPrivateStreams'
import { useAuth } from '~/context/AuthContext'
import { usePreferences } from '~/context/PreferencesContext'
import { WorkspaceSchema } from '~/generated/proto/leapmux/v1/workspace_pb'
import { createDialogState } from '~/hooks/createDialogState'
import { createLinkConfirm } from '~/hooks/createLinkConfirm'
import { createLoadingSignal } from '~/hooks/createLoadingSignal'
import { AvailableProvidersContext } from '~/hooks/useAvailableProviders'
import { useChatAutoFocus } from '~/hooks/useChatAutoFocus'
import { useIsMobileLayout } from '~/hooks/useIsMobileLayout'
import { useLogOut } from '~/hooks/useLogOut'
import { useVisualViewportInset } from '~/hooks/useVisualViewportInset'
import { useWorkspaceConnection } from '~/hooks/useWorkspaceConnection'
import { createBrowserTabIdentity } from '~/lib/browserTabIdentity'
import { attachDismissSoftKeyboardOnTap } from '~/lib/dismissSoftKeyboardOnTap'
import { fatalCloseMessage } from '~/lib/fatalCloseMessage'
import { createImperativeRef } from '~/lib/imperativeRef'
import { createLayoutProjectionMemo } from '~/lib/layout'
import { createRafResizeObserver } from '~/lib/resizeObserver'
import { markSharedAccessEnded } from '~/lib/sharedAccessEnded'
import { isAutoAuthenticated } from '~/lib/systemInfo'
import { interceptUntrustedLinkClicks } from '~/lib/untrustedLinkClicks'
import { createAgentActivityStore } from '~/stores/agentActivity.store'
import { createAgentInputQueueStore } from '~/stores/agentInputQueue.store'
import { createAgentSessionStore } from '~/stores/agentSession.store'
import { createChatStore } from '~/stores/chat.store'
import { createTabTaskScope } from '~/stores/chatBackgroundTasks'
import { createControlStore } from '~/stores/control.store'
import { createLayoutStore } from '~/stores/layout.store'
import { createQuakeTerminalStore } from '~/stores/quakeTerminal.store'
import { createRepoGitStore } from '~/stores/repoGit.store'
import { createTabMetadataStore, useMetadataSweep } from '~/stores/tabMetadata.store'
import { createTabSelectionStore } from '~/stores/tabSelection.store'
import { createTabStatusStore } from '~/stores/tabStatus.store'
import { createTabTunnelStore } from '~/stores/tabTunnel.store'
import { createTabView } from '~/stores/tabView'
import { createWorkerOnlineStore } from '~/stores/workerOnline.store'
import { createWorkerStreamStatusStore } from '~/stores/workerStreamStatus.store'
import { dangerMenuItem } from '~/styles/shared.css'
import { SHARED_TILE_ID, SHARED_WORKSPACE_ID, sharedLayout } from './sharedLayout'
import * as styles from './SharedShell.css'
import { useSharedChats } from './useSharedChats'

function noop() {}

async function refuse() {
  return false
}
const workspaceId = () => SHARED_WORKSPACE_ID

/** Nothing here opens, creates or restarts a tab, so these owners have no work. */
const NO_CREATION = {} as TabCreationCoordinator
const NO_RESTART: AgentRestart = {
  review: () => undefined,
  actionFor: () => undefined,
  requestLoginRecovery: noop,
  captureLoginRecovery: () => undefined,
  requestGatewayRestart: noop,
  reset: noop,
}

/**
 * The whole app of a person who has only shared chats: the list of those chats and one chat.
 *
 * It renders the chat with the same tile renderer and the same stores as the full shell, over a
 * layout that it makes itself. The Hub and the Worker refuse a guest almost everything else, so
 * this shell must not mount a hook that asks for workspaces, Workers, files, git or usage.
 */
export const SharedShell: Component = () => {
  const auth = useAuth()
  const preferences = usePreferences()
  const navigate = useNavigate()
  // A guest has no Preferences, no Workers and no tabs, so the question of Log Out means nothing here.
  const logOut = useLogOut({ dataAtLogOut: 'keep' })
  const isMobileLayout = useIsMobileLayout()
  const { chats, empty, loaded, failed, refresh } = useSharedChats()

  const layoutState = createMemo(() => {
    const userId = auth.hubUserId()
    return userId && loaded()
      ? sharedLayout(userId, chats())
      : null
  })
  const projection = createLayoutProjectionMemo(layoutState)

  const metadata = createTabMetadataStore()
  const tabStatuses = createTabStatusStore()
  const workerOnline = createWorkerOnlineStore()
  const agentActivityStore = createAgentActivityStore()
  const controlStore = createControlStore()
  const view = createTabView({
    projection,
    state: layoutState,
    metadata,
    statuses: tabStatuses,
    agentActivity: agentActivityStore,
  })
  const quakeStore = createQuakeTerminalStore({
    metadata,
    tabForKey: () => undefined,
    closeDelayMs: () => 0,
    isWorkspaceMutatable: () => false,
  })
  const selection = createTabSelectionStore(view, metadata)
  const landmarkLabels = createLandmarkLabelCache()
  const chatStore = createChatStore({ landmarkLabels })
  const agentInputQueueStore = createAgentInputQueueStore(agentId => view.getAgentTab(agentId) !== undefined)
  const agentSessionStore = createAgentSessionStore()
  const layoutStore = createLayoutStore({ getWorkspaceId: workspaceId, projection })
  const repoGitStore = createRepoGitStore()
  onCleanup(repoGitStore.clearAll)
  const settingsLoading = createLoadingSignal(workspaceBootstrapTimeoutMs())
  const agentComposerActionStates = createAgentComposerActionStateStore()

  useMetadataSweep(layoutState, metadata, {
    isBootstrapped: loaded,
    onRetire: (retired, ended) => {
      forgetRetiredAgents({
        agentInputQueueStore,
        agentActivityStore,
        chatStore,
        controlStore,
        releaseAgentComposerActionState: agentComposerActionStates.releaseAgent,
      }, retired, ended)
      tabStatuses.dropTabs(ended)
    },
  })
  const onlineWorkers = createMemo(() => new Set(chats().filter(chat => chat.workerOnline).map(chat => chat.workerId)))
  useTabHydrators({
    hubUserId: auth.hubUserId,
    view,
    metadata,
    onlineWorkerIds: onlineWorkers,
    isAgentOnScreen: tab => selection.activeTabForTile(SHARED_TILE_ID)?.id === tab.id,
  })

  const privateStreams = useWorkerPrivateStreams({
    state: layoutState,
    view,
    metadata,
    quakeStore,
    tabStatuses,
    tabTunnels: createTabTunnelStore(),
    chatStore,
    agentSessionStore,
    workerOnline,
    workerStreamStatus: createWorkerStreamStatusStore(),
    repoGit: repoGitStore,
    agentActivityStore,
    controlStore,
    refreshWorkerInfo: false,
    revealTab: noop,
    revealWorkspace: noop,
  })
  const connection = useWorkspaceConnection({
    chatStore,
    agentInputQueueStore,
    view,
    metadata,
    selection,
    controlStore,
    agentSessionStore,
    agentActivityStore,
    quakeStore,
    settingsLoading,
    repoGitStore,
    workerOnline,
    getActiveQuakeKeyId: () => null,
    getActiveWorkspaceId: workspaceId,
  })
  // A PC that came back is asked at once, without the rest of the retry delay.
  createEffect(on(onlineWorkers, (now, before) => {
    for (const workerId of now) {
      if (before && !before.has(workerId)) {
        connection.reconnectNow(workerId)
        privateStreams.reconnectNow(workerId)
      }
    }
  }))
  // A channel ends when the owner takes a chat away. Read the list at once: the chat then leaves
  // before the streams of its PC report an outage.
  createEffect(on(workerOnline.offlineIds, (now, before) => {
    if ([...now].some(workerId => !before?.has(workerId)))
      refresh()
  }, { defer: true }))
  // A Worker fixes the chats of a guest when the channel opens, and a chat can appear with no change
  // to the shares: its workspace left the archive. A new chat on a known PC needs a new channel.
  const knownWorkers = new Set<string>()
  createEffect(on(chats, (now, before) => {
    const listed = new Set(before?.map(chat => chat.agentId))
    const stale = new Set(now
      .filter(chat => !listed.has(chat.agentId) && knownWorkers.has(chat.workerId))
      .map(chat => chat.workerId))
    for (const chat of now)
      knownWorkers.add(chat.workerId)
    for (const workerId of stale) {
      channelManager.getOrOpenChannel(workerId)
        .then(channelId => channelManager.closeChannel(channelId))
        .catch(noop)
    }
  }))
  onCleanup(channelManager.onFatalClose(info => showStickyWarnToast(fatalCloseMessage(info))))

  const focusEditorRef = createImperativeRef<EditorFocusRequest>()
  const forceScrollToBottomRef = createImperativeRef<() => void>()
  const workspace = create(WorkspaceSchema, { id: SHARED_WORKSPACE_ID })
  // An empty Worker id: the provider and shell lists of a Worker are not for a guest.
  const getCurrentTabContext = () => ({ workerId: '', workingDir: '' })

  const agentOps = useAgentOperations({
    creation: NO_CREATION,
    agentSessionStore,
    agentInputQueueStore,
    chatStore,
    controlStore,
    agentActivityStore,
    view,
    metadata,
    selection,
    getActiveWorkspaceId: workspaceId,
    settingsLoading,
    isActiveWorkspaceMutatable: () => true,
    activeWorkspace: () => workspace,
    getCurrentTabContext,
    isWorkerAvailableForLaunch: () => false,
    openAgentDraft: noop,
    setNewAgentLoadingProvider: noop,
    focusEditor: () => focusEditorRef()?.(),
    forceScrollToBottom: () => forceScrollToBottomRef()?.(),
    releaseAgentComposerActionState: agentComposerActionStates.releaseAgent,
  })
  const termOps = useTerminalOperations({
    creation: NO_CREATION,
    view,
    metadata,
    activeWorkspace: () => workspace,
    isActiveWorkspaceMutatable: () => false,
    getCurrentTabContext,
    isWorkerAvailableForLaunch: () => false,
    openTerminalDraft: noop,
    setNewTerminalLoading: noop,
    setNewShellLoading: noop,
    isQuakeTerminal: () => false,
    isWorkerStreamOnline: workerOnline.isOnline,
    onCloseExitedTab: noop,
  })

  const browserTab = createBrowserTabIdentity()
  onCleanup(browserTab.dispose)

  const tileRenderer = createTileRenderer({
    guest: true,
    // Null unmounts the composer. See `empty`.
    storageAccount: () => empty()
      ? null
      : auth.storageAccount(),
    agentComposerActionStates,
    mruEditorDeps: mruAgentEditorDeps({
      view,
      selection,
      layoutStore,
      floatingWindowStore: undefined,
      getWorkspaceId: workspaceId,
    }),
    stores: {
      view,
      metadata,
      selection,
      chatStore,
      agentInputQueueStore,
      controlStore,
      layoutStore,
      agentSessionStore,
      agentActivityStore,
      repoGitStore,
      workerOnline,
    },
    taskScope: createTabTaskScope({
      getAgentTab: id => view.getAgentTab(id),
      tasksForRoot: rootId => chatStore.backgroundTasks.get(rootId),
    }),
    landmarkLabels,
    ops: { agentOps, termOps },
    queueClientId: browserTab.tabId,
    workspace: {
      activeWorkspace: () => workspace,
      isWorkspaceArchived: () => false,
      isWorkspaceMutatable: () => true,
    },
    tab: {
      handleTabSelect: tab => selection.setActive(tab),
      handleTabClose: refuse,
      closeTabTree: refuse,
      setIsTabEditing: () => noop,
      isTabEditing: () => false,
      closingTabKeys: () => new Set(),
      restart: NO_RESTART,
    },
    newTab: {
      newAgentLoadingProvider: () => null,
      newShellLoading: () => false,
      openAgentDraft: noop,
      openTerminalDraft: noop,
      openBrowser: noop,
    },
    chrome: { isMobileLayout, mobileOverlay: createMobileOverlayState() },
    refs: {
      focusEditorRef,
      getScrollStateRef: createImperativeRef<() => SavedViewportScroll | undefined>(),
      forceScrollToBottomRef,
    },
    settingsLoading,
  })
  useChatAutoFocus(() => tileRenderer.focusedAgentId())

  // A guest reads messages that somebody else's agent wrote, so links pass the same prompt.
  const confirmLinkDialog = createDialogState<LinkConfirmState>()
  const confirmLink = createLinkConfirm(confirmLinkDialog, (trust: UntrustedLinkTrustAction) => {
    if (trust.kind === 'disable-all')
      void preferences.setConfirmUntrustedLinks(false)
    else
      void preferences.addTrustedLinkDomains(trust.patterns)
  })
  const linkPolicy = () => ({
    confirm: preferences.confirmUntrustedLinks(),
    trustedDomains: preferences.trustedLinkDomains(),
  })
  onMount(() => onCleanup(interceptUntrustedLinkClicks(document.body, confirmLink, linkPolicy)))

  const keyPinDialog = createDialogState<KeyPinConfirmState>()
  onCleanup(setConfirmKeyPin((workerId, expectedPublicKeyHex, actualPublicKeyHex, signal, expectedSource) =>
    new Promise((resolve, reject) => {
      signal.throwIfAborted()
      let state: KeyPinConfirmState
      const close = () => {
        if (keyPinDialog.value() === state)
          keyPinDialog.close()
      }
      const abort = () => {
        close()
        reject(signal.reason)
      }
      state = {
        workerId,
        expectedPublicKeyHex,
        actualPublicKeyHex,
        expectedSource,
        resolve: (decision) => {
          if (signal.aborted || keyPinDialog.value() !== state)
            return
          signal.removeEventListener('abort', abort)
          close()
          resolve(decision)
        },
      }
      signal.addEventListener('abort', abort, { once: true })
      keyPinDialog.open(state)
    }),
  ))

  useVisualViewportInset()
  onCleanup(attachDismissSoftKeyboardOnTap())

  /** The chat that a phone shows in place of the list. */
  const [openedId, setOpenedId] = createSignal('')
  const chatOpen = () => chats().some(chat => chat.agentId === openedId())
  /**
   * Every chat that this list has shown. A chat that is taken away keeps an empty place, so the rows
   * beneath it do not move under a click. An empty list starts again.
   */
  const rowIds = createMemo<string[]>((shown) => {
    const now = chats().map(chat => chat.agentId)
    return now.length === 0
      ? []
      : [...shown, ...now.filter(agentId => !shown.includes(agentId))]
  }, [])
  const chatHidden = () => chats().length === 0 || (isMobileLayout() && !chatOpen())
  const chatCovers = () => isMobileLayout() && chatOpen()
  const selectedId = () => selection.activeTabForTile(SHARED_TILE_ID)?.id
  // The pane moves on to another chat by itself. Say so, and take the caret out of the composer, so
  // the rest of a sentence does not go to the wrong chat.
  createEffect(on([chats, selectedId], ([now], before) => {
    const previous = before?.[1]
    if (!previous || now.some(chat => chat.agentId === previous))
      return
    // Keep the chat that the pane moved to, or the old one takes the pane back when it is shared again.
    const current = selection.activeTabForTile(SHARED_TILE_ID)
    if (current)
      selection.setActive(current)
    if (isMobileLayout() && openedId() !== previous)
      return
    setOpenedId('')
    if (document.activeElement instanceof HTMLElement)
      document.activeElement.blur()
    showWarnToast('This chat is no longer shared with you.')
  }))

  const chatTitle = (agentId: string) => {
    const tab = view.getAgentTab(agentId)
    const title = tab?.title || tab?.cachedTitle
    if (title)
      return title
    return chats().find(chat => chat.agentId === agentId)?.workerOnline
      ? 'Shared chat'
      : 'Chat on an offline PC'
  }
  const openChat = (agentId: string) => {
    const tab = view.getAgentTab(agentId)
    if (tab)
      selection.setActive(tab)
    setOpenedId(agentId)
  }
  let loggingOut = false
  const handleLogOut = async () => {
    loggingOut = true
    try {
      if (await logOut.run() && !auth.user())
        navigate('/login', { replace: true })
    }
    finally {
      loggingOut = false
    }
  }
  // The session can also end because the owner removed this person. The sign-in page then says so.
  onCleanup(() => {
    if (!auth.user() && !loggingOut)
      markSharedAccessEnded()
  })

  const [chatHeight, setChatHeight] = createSignal(0)
  const measureChat = (el: HTMLElement) => {
    const observer = createRafResizeObserver((entries) => {
      for (const entry of entries)
        setChatHeight(entry.contentRect.height)
    })
    observer?.observe(el)
    onCleanup(() => observer?.disconnect())
  }

  return (
    <AvailableProvidersContext.Provider value={agentOps.providerStore}>
      <UntrustedLinkConfirmProvider value={{ confirm: confirmLink, policy: linkPolicy }}>
        <ContextSelectionComposer.Provider value={tileRenderer.resolveSelectionDestination}>
          <div class={styles.shell} data-testid="shared-shell">
            <header class={styles.header}>
              <div class={styles.backSlot}>
                <IconButton
                  icon={ChevronLeft}
                  iconSize="lg"
                  size="xl"
                  aria-label="Back"
                  data-testid="shared-back"
                  class={chatCovers()
                    ? ''
                    : styles.backHidden}
                  onClick={() => setOpenedId('')}
                />
              </div>
              <ClippedText
                class={styles.title}
                testId="shared-title"
                text={chatCovers()
                  ? chatTitle(openedId())
                  : 'Shared with Me'}
              />
              <DropdownMenu
                trigger={triggerProps => (
                  <IconButton
                    icon={Menu}
                    iconSize="lg"
                    size="xl"
                    aria-label="Menu"
                    data-testid="shared-menu-trigger"
                    {...triggerProps}
                  />
                )}
                data-testid="shared-menu"
              >
                <AppAboutMenuItem />
                <Show when={!isAutoAuthenticated()}>
                  <hr />
                  <Show when={auth.user()?.email}>
                    {email => <ClippedText class={styles.accountEmail} testId="shared-account-email" text={email()} />}
                  </Show>
                  <button type="button" role="menuitem" class={dangerMenuItem} onClick={() => void handleLogOut()}>
                    {logOut.asks()
                      ? 'Log Out…'
                      : 'Log Out'}
                  </button>
                </Show>
              </DropdownMenu>
            </header>
            <div class={styles.body}>
              <nav
                class={styles.list}
                classList={{ [styles.listBehindChat]: chatOpen() }}
                aria-label="Shared with Me"
                data-testid="shared-chat-list"
              >
                <For each={rowIds()}>
                  {agentId => (
                    <Show
                      when={chats().some(chat => chat.agentId === agentId)}
                      fallback={<div class={styles.endedRow} data-testid="shared-chat-ended">No longer shared</div>}
                    >
                      <button
                        type="button"
                        class={styles.row}
                        aria-current={selectedId() === agentId
                          ? 'true'
                          : undefined}
                        data-testid="shared-chat-row"
                        onClick={() => openChat(agentId)}
                      >
                        <ClippedText text={chatTitle(agentId)} />
                        <span class={styles.rowStatus}>
                          {chats().find(chat => chat.agentId === agentId)?.workerOnline
                            ? ''
                            : 'Offline'}
                        </span>
                      </button>
                    </Show>
                  )}
                </For>
                <Show when={chats().length === 0}>
                  <p class={styles.note} role="status">
                    {loaded()
                      ? `Nothing is shared with ${auth.user()?.email || 'you'} yet. New chats appear here by themselves.`
                      : failed()
                        ? 'Cannot load the shared chats. Trying again…'
                        : 'Loading the shared chats…'}
                  </p>
                </Show>
              </nav>
              <main
                ref={measureChat}
                class={styles.chat}
                classList={{ [styles.chatHidden]: chatHidden() }}
                inert={chatHidden()}
                data-testid="shared-chat"
              >
                {/* Hidden and not removed while no chat is shared: this content already follows the
                    same list, and removing both at once breaks the update. */}
                <ChatDropZone
                  mode={tileRenderer.fileDropMode()}
                  onDrop={(data, shiftKey) => void tileRenderer.handleFileDrop(data, shiftKey)}
                >
                  <div class={mobileTilePaneSlot}>
                    {tileRenderer.renderTileContent(SHARED_TILE_ID, SHARED_WORKSPACE_ID)}
                  </div>
                  <tileRenderer.FocusedAgentEditorPanel containerHeight={chatHeight()} />
                </ChatDropZone>
              </main>
            </div>
          </div>
          {/* A phone selects a chat behind the list. Its prompt waits until the chat is open. */}
          <Show when={!chatHidden()}>
            <tileRenderer.StartupPromptDialog />
          </Show>
          <Show when={confirmLinkDialog.value()} keyed>
            {state => (
              <UntrustedLinkDialog
                request={state.request}
                onResolve={(decision) => {
                  state.resolve(decision)
                  confirmLinkDialog.close()
                }}
              />
            )}
          </Show>
          <Show when={keyPinDialog.value()} keyed>
            {state => <KeyPinMismatchDialog {...state} />}
          </Show>
        </ContextSelectionComposer.Provider>
      </UntrustedLinkConfirmProvider>
    </AvailableProvidersContext.Provider>
  )
}

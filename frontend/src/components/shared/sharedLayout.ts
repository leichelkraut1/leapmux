import type { SharedChat } from '~/generated/proto/leapmux/v1/sharing_pb'
import type { HubUserId } from '~/lib/browserStorage'
import type { LayoutState, LayoutTab } from '~/lib/layout'
import { SplitDirection, TabType } from '~/generated/proto/leapmux/v1/common_pb'
import { NodeKind } from '~/generated/proto/leapmux/v1/layout_pb'
import { TabAttentionMode } from '~/generated/proto/leapmux/v1/tab_creation_pb'
import { emptyLayoutState } from '~/lib/layout'

export const SHARED_WORKSPACE_ID = 'shared-chats'
export const SHARED_TILE_ID = 'shared-chats-tile'

/**
 * The layout that a guest's screen renders: one tile, with one agent tab per shared chat.
 * The Hub holds no layout for a guest, so nothing publishes or stores this one.
 */
export function sharedLayout(userId: HubUserId, chats: readonly SharedChat[]): LayoutState {
  const tabs: Record<string, LayoutTab> = {}
  chats.forEach((chat, index) => {
    tabs[chat.agentId] = {
      tabType: TabType.AGENT,
      tabId: chat.agentId,
      workspaceId: SHARED_WORKSPACE_ID,
      tileId: SHARED_TILE_ID,
      workerId: chat.workerId,
      position: String(index).padStart(6, '0'),
      pinned: false,
      parentTabId: '',
      parentRev: 0n,
      nativeRootAgentId: '',
      attentionMode: TabAttentionMode.NORMAL,
    }
  })
  return {
    ...emptyLayoutState(userId),
    workspaces: {
      [SHARED_WORKSPACE_ID]: { workspaceId: SHARED_WORKSPACE_ID, rootNodeId: SHARED_TILE_ID, pins: [] },
    },
    nodes: {
      [SHARED_TILE_ID]: {
        nodeId: SHARED_TILE_ID,
        workspaceId: SHARED_WORKSPACE_ID,
        kind: NodeKind.LEAF,
        parentId: '',
        position: '',
        direction: SplitDirection.UNSPECIFIED,
        ratios: [],
        gridRows: 0,
        gridCols: 0,
        rowRatios: [],
        colRatios: [],
      },
    },
    tabs,
  }
}

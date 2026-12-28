import { TabAttentionKind } from '~/generated/proto/leapmux/v1/worker_private_pb'
import { showDesktopNotification } from '~/lib/osNotification'

/** What each kind says. A kind with no entry shows no desktop notification. */
const ATTENTION_BODY: Partial<Record<TabAttentionKind, string>> = {
  [TabAttentionKind.INPUT]: 'Needs your answer',
  [TabAttentionKind.COMPLETED]: 'Finished',
  [TabAttentionKind.ERROR]: 'Stopped with an error',
  [TabAttentionKind.EXIT]: 'Exited',
}

export interface AttentionNotification {
  tabId: string
  tabTitle: string
  kind: TabAttentionKind
  /** Shows the tab. A click on the notification calls it. */
  open: () => void
}

/**
 * Show a desktop notification for an agent that needs the user, while the page
 * is hidden and the user turned desktop notifications on. It states the tab and
 * the kind, and never the text of a message.
 *
 * It has no fallback in the window, because the Needs Attention list already
 * holds the same event.
 */
export function showAttentionNotification(notification: AttentionNotification): void {
  const body = ATTENTION_BODY[notification.kind]
  if (body === undefined || document.visibilityState !== 'hidden')
    return
  showDesktopNotification({
    title: notification.tabTitle,
    body,
    // One tag for each tab, so a newer event replaces the older one, and two
    // hidden windows of one browser show one notification.
    tag: `leapmux-attention:${notification.tabId}`,
    open: notification.open,
  }, () => {})
}

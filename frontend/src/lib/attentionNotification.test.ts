import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TabAttentionKind } from '~/generated/proto/leapmux/v1/worker_private_pb'
import { showAttentionNotification } from './attentionNotification'

const showDesktopNotification = vi.hoisted(() => vi.fn())
vi.mock('~/lib/osNotification', () => ({ showDesktopNotification }))

function setVisibility(state: DocumentVisibilityState) {
  Object.defineProperty(document, 'visibilityState', { value: state, configurable: true })
}

describe('showAttentionNotification', () => {
  beforeEach(() => {
    showDesktopNotification.mockClear()
    setVisibility('hidden')
  })
  afterEach(() => setVisibility('visible'))

  it.each([
    [TabAttentionKind.INPUT, 'Needs your answer'],
    [TabAttentionKind.COMPLETED, 'Finished'],
    [TabAttentionKind.ERROR, 'Stopped with an error'],
    [TabAttentionKind.EXIT, 'Exited'],
  ])('states the tab and what happened for kind %s', (kind, body) => {
    const open = vi.fn()
    showAttentionNotification({ tabId: 'a1', tabTitle: 'Builder', kind, open })
    expect(showDesktopNotification).toHaveBeenCalledExactlyOnceWith(
      { title: 'Builder', body, tag: 'leapmux-attention:a1', open },
      expect.any(Function),
    )
  })

  it('shows nothing while the page is visible', () => {
    setVisibility('visible')
    showAttentionNotification({ tabId: 'a1', tabTitle: 'Builder', kind: TabAttentionKind.COMPLETED, open: () => {} })
    expect(showDesktopNotification).not.toHaveBeenCalled()
  })

  it('shows nothing for terminal activity', () => {
    showAttentionNotification({ tabId: 'a1', tabTitle: 'Builder', kind: TabAttentionKind.ACTIVITY, open: () => {} })
    expect(showDesktopNotification).not.toHaveBeenCalled()
  })
})

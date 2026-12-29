import { globalStyle, style } from '@vanilla-extract/css'
import { breakpoints } from '~/styles/tokens'

const phone = `(max-width: ${breakpoints.md - 1}px)`

export const shell = style({
  display: 'flex',
  flexDirection: 'column',
  height: '100%',
  width: '100%',
  overflow: 'hidden',
})

/** The cost and the number of tool calls of a turn are for the owner. */
globalStyle(`${shell} [data-testid="result-divider-totals"]`, {
  display: 'none',
})

/** Fixed height and fixed end slots, so the title can change without moving a button. */
export const header = style({
  display: 'grid',
  gridTemplateColumns: 'auto minmax(0, 1fr) auto',
  alignItems: 'center',
  gap: 'var(--space-2)',
  flexShrink: 0,
  height: '44px',
  padding: '0 var(--space-2)',
  borderBottom: '1px solid var(--border)',
  backgroundColor: 'var(--background)',
})

/** Holds the space of Back on a phone. A wide window shows the list beside the chat. */
export const backSlot = style({
  'display': 'none',
  'width': '36px',
  '@media': {
    [phone]: { display: 'block' },
  },
})

export const backHidden = style({
  visibility: 'hidden',
})

export const title = style({
  // Stated, so the hidden Back slot of a wide window does not pull the menu beside the title.
  gridColumn: 2,
  minWidth: 0,
  paddingInlineStart: 'var(--space-2)',
  fontWeight: 600,
})

export const body = style({
  position: 'relative',
  display: 'flex',
  flex: 1,
  minHeight: 0,
  overflow: 'hidden',
})

export const list = style({
  'width': '260px',
  'flexShrink': 0,
  'overflowY': 'auto',
  'padding': 'var(--space-2)',
  'borderRight': '1px solid var(--border)',
  'backgroundColor': 'var(--card)',
  '@media': {
    [phone]: {
      position: 'absolute',
      inset: 0,
      zIndex: 1,
      width: 'auto',
      borderRight: 'none',
    },
  },
})

/** On a phone the chat covers the whole page once it is open. */
export const listBehindChat = style({
  '@media': {
    [phone]: { visibility: 'hidden' },
  },
})

export const row = style({
  display: 'grid',
  gridTemplateColumns: 'minmax(0, 1fr) 52px',
  alignItems: 'center',
  gap: 'var(--space-2)',
  width: '100%',
  height: '44px',
  padding: '0 var(--space-3)',
  border: 'none',
  borderRadius: 'var(--radius-pill)',
  backgroundColor: 'transparent',
  color: 'var(--foreground)',
  font: 'inherit',
  textAlign: 'start',
  cursor: 'pointer',
  selectors: {
    '&:hover': { backgroundColor: 'var(--hover-veil)' },
    '&[aria-current="true"]': { backgroundColor: 'var(--accent)' },
  },
})

/** The place of a chat that was taken away. As high as `row`. */
export const endedRow = style({
  display: 'flex',
  alignItems: 'center',
  height: '44px',
  padding: '0 var(--space-3)',
  color: 'var(--muted-foreground)',
})

export const rowStatus = style({
  color: 'var(--muted-foreground)',
  fontSize: 'var(--text-8)',
  textAlign: 'end',
})

/** The signed-in account, above Log Out. */
export const accountEmail = style({
  maxWidth: '260px',
  padding: '3px 9px 2px',
  color: 'var(--muted-foreground)',
  fontSize: 'var(--text-8)',
})

export const note = style({
  margin: 0,
  padding: 'var(--space-3)',
  color: 'var(--muted-foreground)',
})

export const chat = style({
  padding: 0,
  display: 'flex',
  flexDirection: 'column',
  flex: 1,
  minWidth: 0,
  minHeight: 0,
  overflow: 'hidden',
  position: 'relative',
})

/** Keeps its size while a phone shows the list, so the reading position stays. */
export const chatHidden = style({
  visibility: 'hidden',
})

import { style } from '@vanilla-extract/css'

/*
 * The page sits in the Preferences dialog, beside its navigation, so the width of the window says
 * little about the room here. These queries ask `page`.
 */
/** The panes go one above the other. */
const narrow = '(width < 720px)'
/** A row has no room for a name beside its controls, so the name takes a line of its own. */
const compact = '(width < 360px)'

/*
 * Every height and column here is fixed on purpose. Names, counts, saves and
 * errors all change while the page is open, and none of them may move a button.
 */

export const page = style({
  containerType: 'inline-size',
  display: 'flex',
  flexDirection: 'column',
  gap: 'var(--space-3)',
  minWidth: 0,
})

export const addRow = style({
  display: 'grid',
  gridTemplateColumns: 'minmax(0, 1fr) auto',
  alignItems: 'center',
  gap: 'var(--space-2)',
})

/** Oat puts a margin above every text field, which would offset it from the button beside it. */
export const field = style({
  marginBlockStart: 0,
})

/** Two lines, and three in one column: the longest refusal of the Hub fits, and the address for a new person. */
export const status = style({
  'height': '3em',
  'overflowY': 'auto',
  'overflowWrap': 'anywhere',
  'fontSize': 'var(--text-7)',
  'lineHeight': 1.5,
  '@container': {
    [narrow]: { height: '4.5em' },
  },
})

export const panes = style({
  'display': 'grid',
  'gridTemplateColumns': 'minmax(0, 1fr) minmax(0, 1fr)',
  'gap': 'var(--space-4)',
  '@container': {
    [narrow]: { gridTemplateColumns: 'minmax(0, 1fr)' },
  },
})

export const pane = style({
  display: 'flex',
  flexDirection: 'column',
  gap: 'var(--space-2)',
  minWidth: 0,
})

export const paneTitle = style({
  display: 'flex',
  height: '1.5em',
  margin: 0,
  fontSize: 'var(--text-7)',
  fontWeight: 'var(--font-medium)',
  lineHeight: 1.5,
})

/** Holds the filter's height beside it, so both lists start on one line. */
export const paneHint = style({
  'display': 'flex',
  'alignItems': 'center',
  'height': '2.5rem',
  'fontSize': 'var(--text-8)',
  'color': 'var(--muted-foreground)',
  '@container': {
    [narrow]: { display: 'none' },
  },
})

export const filter = style([field, {
  height: '2.5rem',
}])

export const list = style({
  // Holds the hidden text of the counts inside this scroll area.
  position: 'relative',
  height: '20rem',
  margin: 0,
  padding: 'var(--space-1)',
  overflowY: 'auto',
  scrollbarGutter: 'stable',
  listStyle: 'none',
  border: '1px solid var(--border)',
  borderRadius: 'var(--radius-medium)',
})

/** Short in one column, so the chats below it are in reach of a tap on a person. */
export const peopleList = style([list, {
  '@container': {
    [narrow]: { height: '11rem' },
  },
}])

export const retryButton = style({
  justifySelf: 'start',
})

const row = style({
  display: 'grid',
  gridTemplateColumns: 'minmax(0, 1fr)',
  alignItems: 'center',
  gap: 'var(--space-2)',
  boxSizing: 'border-box',
  height: '2.5rem',
  margin: 0,
  padding: '0 var(--space-2)',
  borderRadius: 'var(--radius-small)',
  fontSize: 'var(--text-7)',
})

export const personRow = style([row, {
  'gridTemplateColumns': 'minmax(0, 1fr) 4rem 6rem',
  '@container': {
    [compact]: {
      gridTemplateColumns: 'minmax(0, 1fr) 6rem',
      gridTemplateRows: '2rem 2rem',
      alignContent: 'center',
      rowGap: 0,
      height: '4.5rem',
    },
  },
}])

export const personRowSelected = style({
  backgroundColor: 'var(--accent)',
})

export const personButton = style({
  all: 'unset',
  display: 'flex',
  alignItems: 'center',
  minWidth: 0,
  height: '100%',
  cursor: 'pointer',
  selectors: {
    '&:focus-visible': { outline: '2px solid var(--ring)', outlineOffset: '-2px' },
  },
})

/** After `personButton`, whose `all: unset` would undo it. */
export const personName = style({
  '@container': {
    [compact]: { gridColumn: '1 / -1' },
  },
})

export const count = style({
  textAlign: 'end',
  fontVariantNumeric: 'tabular-nums',
  color: 'var(--muted-foreground)',
})

/** The word in place of a count and a Remove button: "Admin" or "Removed". */
export const personNote = style({
  'gridColumn': '2 / -1',
  'textAlign': 'end',
  'color': 'var(--muted-foreground)',
  '@container': {
    [compact]: { gridColumn: '1 / -1' },
  },
})

export const removeButton = style({
  width: '6rem',
  selectors: {
    // In dark mode the usual border has nearly the colour of the selected row.
    [`${personRowSelected} &`]: { borderColor: 'var(--muted-foreground)' },
  },
})

export const workspaceRow = style([row, {
  fontSize: 'var(--text-8)',
  fontWeight: 'var(--font-medium)',
  color: 'var(--muted-foreground)',
}])

export const chatItem = style({
  margin: 0,
})

export const chatRow = style([row, {
  'gridTemplateColumns': 'auto minmax(0, 1fr) 7rem',
  'cursor': 'pointer',
  '@container': {
    [compact]: {
      gridTemplateColumns: 'auto minmax(0, 1fr)',
      gridTemplateRows: '1.5rem 1.5rem',
      alignContent: 'center',
      rowGap: 0,
      height: '3.5rem',
    },
  },
}])

export const chatTitle = style({
  '@container': {
    [compact]: { gridColumn: 2 },
  },
})

export const chatWorker = style({
  'color': 'var(--muted-foreground)',
  'textAlign': 'end',
  '@container': {
    [compact]: { gridColumn: 2, textAlign: 'start' },
  },
})

export const emptyRow = style([row, {
  color: 'var(--muted-foreground)',
}])

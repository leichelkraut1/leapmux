import { style } from '@vanilla-extract/css'

export const search = style({
  flexShrink: 0,
  width: '100%',
})

// One line of fixed height, so a new status never moves the results below it.
export const status = style({
  flexShrink: 0,
  height: 'calc(var(--text-7) * 1.5)',
  margin: 'var(--space-2) 0',
  lineHeight: 1.5,
  fontSize: 'var(--text-7)',
  color: 'var(--muted-foreground)',
})

export const results = style({
  flex: '1 1 0',
  minHeight: 0,
  overflowY: 'auto',
  margin: 0,
  padding: 0,
  listStyle: 'none',
})

export const hit = style({
  display: 'grid',
  gridTemplateColumns: 'minmax(0, 1fr) auto',
  gap: 'var(--space-1) var(--space-3)',
  width: '100%',
  padding: 'var(--space-2)',
  border: 'none',
  borderRadius: 'var(--radius-medium)',
  background: 'transparent',
  color: 'var(--foreground)',
  font: 'inherit',
  textAlign: 'start',
  whiteSpace: 'normal',
  overflowWrap: 'anywhere',
  selectors: {
    '&:hover:not(:disabled)': {
      background: 'var(--accent)',
    },
  },
})

export const title = style({
  fontWeight: 'var(--font-semibold)',
})

/** A title whose match is bold, so the rest is not. */
export const matchedTitle = style({
  fontWeight: 'var(--font-normal)',
})

export const meta = style({
  fontSize: 'var(--text-8)',
  color: 'var(--muted-foreground)',
})

export const wholeRow = style({
  gridColumn: '1 / -1',
})

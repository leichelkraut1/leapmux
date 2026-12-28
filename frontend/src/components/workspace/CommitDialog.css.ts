import { globalStyle, style } from '@vanilla-extract/css'

export const dialog = style({})

/** Wide enough for the spinner and "Committing…", so Cancel does not move. */
globalStyle(`${dialog} button[type="submit"]`, {
  minWidth: '10rem',
})

export const message = style({
  width: '100%',
  minHeight: '6rem',
  resize: 'vertical',
})

export const checkboxRow = style({
  display: 'grid',
  gridTemplateColumns: 'auto 1fr',
  alignItems: 'center',
  gap: 'var(--space-2)',
  margin: 0,
})

/**
 * The hint, or the error in its place. The fixed height keeps the buttons in
 * place when a commit hook prints many lines.
 */
export const note = style({
  height: '4.5rem',
  overflowY: 'auto',
  whiteSpace: 'pre-wrap',
  overflowWrap: 'anywhere',
  fontSize: 'var(--text-7)',
  color: 'var(--muted-foreground)',
})

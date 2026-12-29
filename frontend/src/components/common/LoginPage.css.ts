import { style } from '@vanilla-extract/css'

export const container = style({
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  height: '100%',
  backgroundColor: 'var(--background)',
})

/**
 * The sign-in page hangs from a fixed line instead of the middle of the
 * window: a centred card moves its buttons whenever its height changes.
 */
export const loginContainer = style([container, {
  alignItems: 'flex-start',
  boxSizing: 'border-box',
  padding: '12vh var(--space-4) var(--space-4)',
  overflowY: 'auto',
  // A message that makes the page taller must not move the card sideways.
  scrollbarGutter: 'stable both-edges',
}])

/** Holds one provider button's height while the provider list loads. */
export const providerSlot = style({
  minHeight: '3rem',
})

export const providerSkeleton = style({
  height: '3rem',
})

export const lateProviders = style({
  marginTop: 'var(--space-4)',
})

/** Holds the refusal line whether or not there is one, so the control below stays put. */
export const deniedSlot = style({
  minHeight: '3em',
  marginTop: 'var(--space-2)',
  fontSize: 'var(--text-7)',
  color: 'var(--danger-text)',
})

export const passwordForm = style({
  marginTop: 'var(--space-4)',
})

export const authFooter = style({
  marginTop: 'var(--space-4)',
  fontSize: 'var(--text-8)',
})

export const resetRecovery = style({
  marginBottom: 'var(--space-4)',
})

export const verificationMessage = style({
  padding: 'var(--space-4) 0',
})

export const inlineLink = style({
  marginTop: 'var(--space-2)',
  display: 'inline-block',
})

export const oauthButton = style({
  'display': 'flex',
  'alignItems': 'center',
  'justifyContent': 'center',
  'padding': 'var(--space-3) var(--space-4)',
  'borderRadius': 'var(--radius-medium)',
  'border': '1px solid var(--border)',
  'backgroundColor': 'var(--card)',
  'color': 'var(--foreground)',
  'textDecoration': 'none',
  'fontSize': 'var(--text-7)',
  'fontWeight': 'var(--font-normal)',
  'cursor': 'pointer',
  'transition': 'background-color 0.15s',
  ':hover': {
    backgroundColor: 'var(--accent)',
  },
})

export const loadingCenter = style({
  display: 'flex',
  justifyContent: 'center',
  padding: 'var(--space-6) 0',
})

export const providerHint = style({
  fontSize: 'var(--text-7)',
  color: 'var(--muted-foreground)',
  margin: '0 0 var(--space-4)',
})

export const passkeyHint = style({
  fontSize: 'var(--text-7)',
  color: 'var(--muted-foreground)',
  margin: 0,
})

/** After `passkeyHint`, whose zero margin it must win over. */
export const message = style({
  marginTop: 'var(--space-4)',
})

export const divider = style({
  'display': 'flex',
  'alignItems': 'center',
  'gap': 'var(--space-3)',
  'margin': 'var(--space-4) 0',
  'color': 'var(--muted-foreground)',
  'fontSize': 'var(--text-8)',
  '::before': {
    content: '""',
    flex: 1,
    borderTop: '1px solid var(--border)',
  },
  '::after': {
    content: '""',
    flex: 1,
    borderTop: '1px solid var(--border)',
  },
})

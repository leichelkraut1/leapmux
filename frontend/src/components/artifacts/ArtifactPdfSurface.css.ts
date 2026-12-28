import { style } from '@vanilla-extract/css'

// A PDF page is white paper in every theme, as in a browser's PDF viewer, so
// its colour is not a palette role. PDF.js paints the same white when it
// renders a page. This fill covers the moment after a resize clears the canvas
// and before PDF.js paints it again, so the page does not flash the panel
// colour.
export const artifactPdfCanvas = style({
  display: 'block',
  // The inline size is the size of the page. Oat's `max-width: 100%` or a flex
  // shrink would reduce only the width of a page wider than the stage.
  flexShrink: 0,
  maxWidth: 'none',
  marginInline: 'auto',
  backgroundColor: '#ffffff',
  boxShadow: 'var(--shadow-small)',
})

/** A number in the toolbar. The caller reserves the width of its longest value, so that no button moves. */
export const pdfToolbarNumber = style({
  display: 'inline-block',
  fontVariantNumeric: 'tabular-nums',
})

/** The zoom label. Its longest value is `300%`, and `%` is wider than one digit. */
export const pdfZoomLabel = style([pdfToolbarNumber, {
  minWidth: '5ch',
  textAlign: 'center',
}])

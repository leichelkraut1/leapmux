import type { JSX } from 'solid-js'
import type { Sheet, Workbook } from './spreadsheet'
import type { SelectionDestination } from '~/components/common/selectionDestination'
import { createEffect, createSignal, on, onCleanup, Show } from 'solid-js'
import { SelectMenu } from '~/components/common/SelectMenu'
import { FileTable } from './FileTable'
import * as styles from './FileViewer.css'
import { openWorkbook } from './spreadsheet'

export function SpreadsheetFileView(props: {
  bytes: Uint8Array
  filePath: string
  visible: boolean
  selectionDestination?: SelectionDestination | undefined
}): JSX.Element {
  const [workbook, setWorkbook] = createSignal<Workbook>()
  const [chosenSheet, setChosenSheet] = createSignal('')
  const [sheet, setSheet] = createSignal<Sheet>()
  const [failure, setFailure] = createSignal('')

  // The previous workbook stays on the screen while a changed file loads.
  createEffect(on(() => props.bytes, (bytes) => {
    let current = true
    onCleanup(() => current = false)
    openWorkbook(bytes).then((next) => {
      if (current) {
        setFailure('')
        setWorkbook(next)
      }
    }, () => {
      if (current) {
        setWorkbook(undefined)
        setSheet(undefined)
        setFailure('LeapMux cannot preview this spreadsheet. Download the file to open it on this computer.')
      }
    })
  }))

  /** The position of the chosen sheet, or the first sheet when the file no longer has it. */
  const sheetIndex = () => Math.max(0, workbook()?.sheetNames.indexOf(chosenSheet()) ?? 0)

  createEffect(on([workbook, sheetIndex], ([book, index]) => {
    if (!book)
      return
    let current = true
    onCleanup(() => current = false)
    book.readSheet(index).then((next) => {
      if (current) {
        setFailure('')
        setSheet(next)
      }
    }, () => {
      if (current) {
        setSheet(undefined)
        setFailure('LeapMux cannot preview this sheet. Download the file to open it on this computer.')
      }
    })
  }))

  return (
    <div class={styles.spreadsheet}>
      <Show when={workbook()}>
        {book => (
          <div class={styles.spreadsheetControls}>
            <div class={styles.sheetMenu}>
              <SelectMenu
                ariaLabel="Sheet"
                value={book().sheetNames[sheetIndex()] ?? ''}
                options={book().sheetNames.map(name => ({ value: name, label: name }))}
                emptyLabel="No sheets"
                onChange={(name) => {
                  if (name === book().sheetNames[sheetIndex()])
                    return
                  setFailure('')
                  setSheet(undefined)
                  setChosenSheet(name)
                }}
              />
            </div>
            <Show when={sheet()?.cut}>
              <span role="status">The sheet is too large to show completely. Download the file to see all cells.</span>
            </Show>
          </div>
        )}
      </Show>
      <Show
        when={sheet()}
        fallback={<p class={styles.spreadsheetStatus} role="status">{failure() || 'Loading spreadsheet…'}</p>}
      >
        {shown => (
          <Show
            when={shown().table.rows.length > 0}
            fallback={<p class={styles.spreadsheetStatus} role="status">This sheet is empty.</p>}
          >
            <FileTable
              table={shown().table}
              filePath={props.filePath}
              visible={props.visible}
              selectionDestination={props.selectionDestination}
            />
          </Show>
        )}
      </Show>
    </div>
  )
}

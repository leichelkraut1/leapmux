import type { JSX } from 'solid-js'
import type { SelectionDestination } from '~/components/common/selectionDestination'
import type { ArtifactTableData } from '~/generated/proto/leapmux/v1/artifact_pb'
import { ArtifactTable } from '~/components/artifacts/ArtifactTable'
import { SelectionQuotePopover } from '~/components/common/SelectionQuotePopover'
import * as styles from './FileViewer.css'

/** The table of a CSV file or of one sheet, with the same quote toolbar as the text of a file. */
export function FileTable(props: {
  table: ArtifactTableData
  filePath: string
  visible: boolean
  selectionDestination?: SelectionDestination | undefined
}): JSX.Element {
  return (
    <SelectionQuotePopover
      class={styles.fileTable}
      active={props.visible}
      destination={props.selectionDestination}
      sourceFilePath={props.filePath}
    >
      <ArtifactTable table={props.table} />
    </SelectionQuotePopover>
  )
}

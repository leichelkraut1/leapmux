// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { MAX_ARTIFACT_DELIMITED_CELLS, MAX_ARTIFACT_DELIMITED_COLUMNS, MAX_ARTIFACT_ROWS } from '~/generated/contracts/artifacts'
import { xlsxWorkbook } from '~/test-support/xlsxFixture'
import { MAX_PART_BYTES, MAX_SHEET_TEXT_CHARS, openWorkbook } from './spreadsheet'

async function readFirst(data: string, extra?: Record<string, string | Uint8Array>) {
  const { table, cut } = await (await openWorkbook(xlsxWorkbook({ Data: data }, extra))).readSheet(0)
  return { columns: table.columns, rows: table.rows.map(row => row.cells), ids: table.rows.map(row => row.id), cut }
}

describe('openWorkbook', () => {
  it('reads the text of each cell type and keeps the position of each cell', async () => {
    expect(await readFirst(`
      <row r="2"><c r="A2" t="s"><v>0</v></c><c r="C2" t="s"><v>1</v></c></row>
      <row r="3"/>
      <row r="5">
        <c r="A5"><f>0.1+0.2</f><v>0.30000000000000004</v></c>
        <c r="B5" t="b"><v>1</v></c>
        <c r="C5" t="inlineStr"><is><t>inline</t></is></c>
        <c r="D5" t="e"><v>#N/A</v></c>
        <c r="E5" t="str"><v>formula text</v></c>
      </row>`)).toEqual({
      columns: ['A', 'B', 'C', 'D', 'E'],
      rows: [
        ['Part', '', 'Blue bolt', '', ''],
        ['0.3', 'TRUE', 'inline', '#N/A', 'formula text'],
      ],
      ids: ['row-2', 'row-5'],
      cut: false,
    })
  })

  it('leaves a typed cell without a value blank', async () => {
    const { rows } = await readFirst('<row><c t="s"/><c t="b"/><c><v>1</v></c></row>')
    expect(rows).toEqual([['', '', '1']])
  })

  it('shows a date and a time instead of the stored number', async () => {
    const { rows } = await readFirst('<row><c s="1"><v>46019</v></c><c s="2"><v>46019.5</v></c><c s="3"><v>0.25</v></c><c s="0"><v>46019</v></c></row>')
    expect(rows).toEqual([['2025-12-28', '2025-12-28 12:00:00', '06:00:00', '46019']])
  })

  it('lists the sheets in order and reads each one', async () => {
    const workbook = await openWorkbook(xlsxWorkbook({
      First: '<row><c><v>1</v></c></row>',
      Second: '<row><c><v>2</v></c></row>',
    }))
    expect(workbook.sheetNames).toEqual(['First', 'Second'])
    expect((await workbook.readSheet(1)).table.rows[0]?.cells).toEqual(['2'])
  })

  it('cuts a sheet at the row, column and cell limits', async () => {
    const tall = await readFirst('<row><c><v>1</v></c></row>'.repeat(MAX_ARTIFACT_ROWS + 1))
    expect([tall.rows.length, tall.cut]).toEqual([MAX_ARTIFACT_ROWS, true])

    const wide = await readFirst(`<row>${'<c><v>1</v></c>'.repeat(MAX_ARTIFACT_DELIMITED_COLUMNS + 1)}</row>`)
    expect([wide.columns.length, wide.columns.at(-1), wide.cut]).toEqual([MAX_ARTIFACT_DELIMITED_COLUMNS, 'DX', true])

    const large = await readFirst(`<row>${'<c><v>1</v></c>'.repeat(100)}</row>`.repeat(201))
    expect([large.rows.length * 100, large.cut]).toEqual([MAX_ARTIFACT_DELIMITED_CELLS, true])
  })

  it('cuts the text of a sheet whose cells repeat one long shared string', async () => {
    const { rows, cut } = await readFirst('<row><c t="s"><v>0</v></c><c t="s"><v>0</v></c></row>'.repeat(100), {
      'xl/sharedStrings.xml': `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>${'x'.repeat(300_000)}</t></si></sst>`,
    })
    expect(rows.flat().reduce((sum, text) => sum + text.length, 0)).toBe(MAX_SHEET_TEXT_CHARS)
    expect(cut).toBe(true)
  })

  it('reads a number format code of any length without a delay', async () => {
    const start = performance.now()
    const { rows } = await readFirst('<row><c s="0"><v>46019</v></c></row>', {
      'xl/styles.xml': `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts><numFmt numFmtId="164" formatCode="${'['.repeat(200_000)}"/></numFmts><cellXfs><xf numFmtId="164"/></cellXfs></styleSheet>`,
    })
    expect(rows).toEqual([['46019']])
    // Time that grows with the square of the length takes much longer here.
    expect(performance.now() - start).toBeLessThan(20_000)
  })

  it('refuses a part that unpacks past the size limit', async () => {
    const bytes = xlsxWorkbook({ Data: '' }, { 'xl/worksheets/sheet1.xml': new Uint8Array(MAX_PART_BYTES + 1) })
    expect(bytes.length).toBeLessThan(MAX_PART_BYTES / 100)
    await expect((await openWorkbook(bytes)).readSheet(0)).rejects.toThrow('too large')
  })

  it('refuses a document type, which can declare expanding entities', async () => {
    await expect(readFirst('', { 'xl/worksheets/sheet1.xml': '<!DOCTYPE a [<!ENTITY b "c">]><worksheet>&b;</worksheet>' })).rejects.toThrow('document type')
  })

  it('refuses a file that is not a workbook', async () => {
    await expect(openWorkbook(new TextEncoder().encode('Part,Count'))).rejects.toThrow('ZIP')
    await expect(openWorkbook(xlsxWorkbook({}))).rejects.toThrow('no sheets')
  })
})

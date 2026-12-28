import type { ArtifactTableData } from '~/generated/proto/leapmux/v1/artifact_pb'
import { create } from '@bufbuild/protobuf'
import { MAX_ARTIFACT_DELIMITED_CELLS, MAX_ARTIFACT_DELIMITED_COLUMNS, MAX_ARTIFACT_ROWS } from '~/generated/contracts/artifacts'
import { ArtifactTableDataSchema } from '~/generated/proto/leapmux/v1/artifact_pb'

/** The most bytes that one part of a workbook can unpack to. A larger part is refused. */
export const MAX_PART_BYTES = 16 * 1024 * 1024
/**
 * The most characters that the cells of one table hold together, as in a CSV
 * preview. Many cells can use one shared string, so a small part can hold a
 * table that is too large for the page.
 */
export const MAX_SHEET_TEXT_CHARS = 1024 * 1024
/** The compressed bytes given to the decompressor at a time. */
const INPUT_CHUNK_BYTES = 16 * 1024
/** The longest number format code that a spreadsheet program accepts. The rest of a longer code is ignored. */
const MAX_FORMAT_CODE_CHARS = 255

export interface Sheet {
  table: ArtifactTableData
  /** Whether the sheet has more cells or text than the table holds. */
  cut: boolean
}

export interface Workbook {
  sheetNames: string[]
  readSheet: (index: number) => Promise<Sheet>
}

type ReadPart = (name: string) => Promise<Document | undefined>

async function inflate(data: Uint8Array): Promise<Uint8Array<ArrayBuffer>> {
  // A decompressor can unpack one whole input chunk before the reader sees any
  // of it, at up to 1000 times its size. Small chunks let the cap below stop it.
  let offset = 0
  const input = new ReadableStream<Uint8Array<ArrayBuffer>>({
    pull(controller) {
      if (offset >= data.length) {
        controller.close()
        return
      }
      controller.enqueue(data.slice(offset, offset + INPUT_CHUNK_BYTES))
      offset += INPUT_CHUNK_BYTES
    },
  })
  const reader = input.pipeThrough(new DecompressionStream('deflate-raw')).getReader()
  const chunks: Uint8Array[] = []
  let size = 0
  for (let next = await reader.read(); !next.done; next = await reader.read()) {
    size += next.value.length
    if (size > MAX_PART_BYTES) {
      void reader.cancel().catch(() => {})
      throw new Error('A part of the spreadsheet is too large.')
    }
    chunks.push(next.value)
  }
  const result = new Uint8Array(size)
  let end = 0
  for (const chunk of chunks) {
    result.set(chunk, end)
    end += chunk.length
  }
  return result
}

/** Open a ZIP archive, and return a reader of its XML parts. */
function openArchive(bytes: Uint8Array): ReadPart {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  // The end record is at the end of the file, before a comment of at most 65,535 bytes.
  let end = bytes.length - 22
  while (end >= 0 && view.getUint32(end, true) !== 0x06054B50)
    end--
  if (end < 0)
    throw new Error('The file is not a ZIP archive.')

  const decoder = new TextDecoder()
  const parts = new Map<string, { method: number, size: number, offset: number }>()
  let entry = view.getUint32(end + 16, true)
  for (let left = view.getUint16(end + 10, true); left > 0; left--) {
    if (view.getUint32(entry, true) !== 0x02014B50)
      throw new Error('The ZIP archive is damaged.')
    const nameEnd = entry + 46 + view.getUint16(entry + 28, true)
    parts.set(decoder.decode(bytes.subarray(entry + 46, nameEnd)), {
      method: view.getUint16(entry + 10, true),
      size: view.getUint32(entry + 20, true),
      offset: view.getUint32(entry + 42, true),
    })
    entry = nameEnd + view.getUint16(entry + 30, true) + view.getUint16(entry + 32, true)
  }

  return async (name) => {
    const part = parts.get(name)
    if (!part)
      return undefined
    const start = part.offset + 30 + view.getUint16(part.offset + 26, true) + view.getUint16(part.offset + 28, true)
    const data = bytes.subarray(start, start + part.size)
    if ((part.method !== 0 && part.method !== 8) || data.length !== part.size || data.length > MAX_PART_BYTES)
      throw new Error('The ZIP archive has a part that cannot be read.')
    const text = decoder.decode(part.method === 0
      ? data
      : await inflate(data))
    // A workbook never has a document type, which could declare expanding entities.
    if (text.includes('<!DOCTYPE'))
      throw new Error('The spreadsheet has a document type.')
    const document = new DOMParser().parseFromString(text, 'application/xml')
    if (document.getElementsByTagName('parsererror').length > 0)
      throw new Error('The spreadsheet has invalid XML.')
    return document
  }
}

/** The descendants with this local name, in each XML namespace. */
function elements(parent: Document | Element | undefined, name: string): Element[] {
  return parent
    ? [...parent.getElementsByTagNameNS('*', name)]
    : []
}

function children(parent: Element, name: string): Element[] {
  return [...parent.children].filter(child => child.localName === name)
}

/** The text of a shared or inline string, without its phonetic guide. */
function richText(parent: Element | undefined): string {
  return elements(parent, 't')
    .filter(text => text.parentElement?.localName !== 'rPh')
    .map(text => text.textContent)
    .join('')
}

/** The date and time parts that a number format shows. */
interface DateFormat {
  date: boolean
  time: boolean
}

function dateFormat(id: number, code: string | undefined): DateFormat | undefined {
  if (code === undefined) {
    return {
      date: (id >= 14 && id <= 17) || id === 22,
      time: (id >= 18 && id <= 22) || (id >= 45 && id <= 47),
    }
  }
  // Remove literal text, escaped characters, and colors or locales. Keep `[h]`, an elapsed time.
  const letters = code
    .replace(/"[^"]*"|\\.|_.|\*./g, '')
    .replace(/\[(?!h+\]|m+\]|s+\])[^[\]]*\]/gi, '')
    .replace(/general/gi, '')
  const time = /[hs]/i.test(letters)
  // `m` is a minute beside an hour or a second, and a month elsewhere.
  return { date: /[dy]/i.test(letters) || (!time && /m/i.test(letters)), time }
}

/** The date format of each cell style. */
function readStyles(styles: Document | undefined): (DateFormat | undefined)[] {
  const codes = new Map(elements(styles, 'numFmt').map(format => [
    Number(format.getAttribute('numFmtId')),
    (format.getAttribute('formatCode') ?? '').slice(0, MAX_FORMAT_CODE_CHARS),
  ]))
  return elements(elements(styles, 'cellXfs')[0], 'xf').map((style) => {
    const id = Number(style.getAttribute('numFmtId'))
    return dateFormat(id, codes.get(id))
  })
}

function numberText(value: string, format: DateFormat | undefined, date1904: boolean): string {
  const number = Number(value)
  if (value === '' || !Number.isFinite(number))
    return value
  if (format?.date || format?.time) {
    // Day 0 is 1899-12-30, because the format counts a February 29 in 1900 that did not exist.
    const epoch = date1904
      ? Date.UTC(1904, 0, 1)
      : Date.UTC(1899, 11, 30)
    const date = new Date(epoch + Math.round(number * 86_400) * 1000)
    if (number >= 0 && !Number.isNaN(date.getTime())) {
      const [day = '', time = ''] = date.toISOString().slice(0, 19).split('T')
      if (format.date) {
        return format.time
          ? `${day} ${time}`
          : day
      }
      if (number < 1)
        return time
    }
  }
  // Fifteen digits, as spreadsheets show, so that 0.1 + 0.2 reads 0.3.
  return String(Number(number.toPrecision(15)))
}

function columnName(index: number): string {
  let name = ''
  for (let left = index + 1; left > 0; left = Math.floor((left - 1) / 26))
    name = String.fromCharCode(65 + ((left - 1) % 26)) + name
  return name
}

/** The zero-based column of a cell reference such as `AB12`, or undefined. */
function columnIndex(reference: string | null): number | undefined {
  const letters = reference?.match(/^[A-Z]{1,3}/i)?.[0].toUpperCase()
  if (!letters)
    return undefined
  let index = 0
  for (const letter of letters)
    index = index * 26 + letter.charCodeAt(0) - 64
  return index - 1
}

function readTable(name: string, sheet: Document, cellText: (cell: Element) => string): Sheet {
  const rows: { id: string, cells: Map<number, string> }[] = []
  let cut = false
  let width = 0
  let textLeft = MAX_SHEET_TEXT_CHARS
  let rowNumber = 0
  for (const row of elements(sheet, 'row')) {
    rowNumber = Number(row.getAttribute('r')) || rowNumber + 1
    const cells = new Map<number, string>()
    let column = -1
    for (const cell of children(row, 'c')) {
      column = columnIndex(cell.getAttribute('r')) ?? column + 1
      const text = cellText(cell)
      if (text === '')
        continue
      if (column >= MAX_ARTIFACT_DELIMITED_COLUMNS || textLeft === 0) {
        cut = true
        continue
      }
      const shown = text.slice(0, textLeft)
      textLeft -= shown.length
      cut ||= shown.length < text.length
      cells.set(column, shown)
    }
    if (cells.size === 0)
      continue
    if (rows.length === MAX_ARTIFACT_ROWS) {
      cut = true
      break
    }
    width = Math.max(width, ...[...cells.keys()].map(index => index + 1))
    rows.push({ id: `row-${rowNumber}`, cells })
  }
  const limit = Math.floor(MAX_ARTIFACT_DELIMITED_CELLS / Math.max(1, width))
  return {
    cut: cut || rows.length > limit,
    table: create(ArtifactTableDataSchema, {
      title: name,
      columns: Array.from({ length: width }, (_, index) => columnName(index)),
      rows: rows.slice(0, limit).map(row => ({
        id: row.id,
        cells: Array.from({ length: width }, (_, index) => row.cells.get(index) ?? ''),
      })),
    }),
  }
}

/**
 * Open an `.xlsx` workbook to read the values of its cells. The file is
 * untrusted: each part has a size limit, and the reader runs no formula, macro
 * or link. Rejects a file that it cannot read, such as an encrypted workbook.
 */
export async function openWorkbook(bytes: Uint8Array): Promise<Workbook> {
  const readPart = openArchive(bytes)
  const workbook = await readPart('xl/workbook.xml')
  const targets = new Map<string, { type: string, path: string }>()
  for (const relation of elements(await readPart('xl/_rels/workbook.xml.rels'), 'Relationship')) {
    const target = relation.getAttribute('Target') ?? ''
    targets.set(relation.getAttribute('Id') ?? '', {
      type: relation.getAttribute('Type')?.split('/').at(-1) ?? '',
      path: target.startsWith('/')
        ? target.slice(1)
        : `xl/${target}`,
    })
  }
  const readTarget = async (type: string) => {
    const target = [...targets.values()].find(candidate => candidate.type === type)
    return target && readPart(target.path)
  }

  const sheets = elements(workbook, 'sheet').flatMap((sheet) => {
    const id = [...sheet.attributes].find(attribute => attribute.localName === 'id')?.value ?? ''
    const target = targets.get(id)
    return target?.type === 'worksheet'
      ? [{ name: sheet.getAttribute('name') ?? '', path: target.path }]
      : []
  })
  if (sheets.length === 0)
    throw new Error('The file has no sheets.')

  const strings = elements(await readTarget('sharedStrings'), 'si').map(richText)
  const styles = readStyles(await readTarget('styles'))
  const date1904 = ['1', 'true'].includes(elements(workbook, 'workbookPr')[0]?.getAttribute('date1904') ?? '')

  function cellText(cell: Element): string {
    const type = cell.getAttribute('t')
    const value = children(cell, 'v')[0]?.textContent ?? ''
    // Some writers keep the type on a blank cell, and Number('') is 0.
    if (value === '' && type !== 'inlineStr')
      return ''
    switch (type) {
      case 's':
        return strings[Number(value)] ?? ''
      case 'inlineStr':
        return richText(cell)
      case 'b':
        return value === '1'
          ? 'TRUE'
          : 'FALSE'
      case 'str':
      case 'e':
      case 'd':
        return value
      default:
        return numberText(value, styles[Number(cell.getAttribute('s'))], date1904)
    }
  }

  return {
    sheetNames: sheets.map(sheet => sheet.name),
    readSheet: async (index) => {
      const sheet = sheets[index]
      const document = sheet && await readPart(sheet.path)
      if (!document)
        throw new Error('The sheet is missing.')
      return readTable(sheet.name, document, cellText)
    },
  }
}

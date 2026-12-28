import { Buffer } from 'node:buffer'
import { deflateRawSync } from 'node:zlib'

/** Pack parts into a ZIP archive, as a spreadsheet program does. */
export function zipArchive(parts: Record<string, string | Uint8Array>): Uint8Array<ArrayBuffer> {
  const local: Uint8Array[] = []
  const central: Uint8Array[] = []
  let offset = 0
  for (const [path, content] of Object.entries(parts)) {
    const name = new TextEncoder().encode(path)
    const data = deflateRawSync(content)
    const header = new DataView(new ArrayBuffer(30))
    header.setUint32(0, 0x04034B50, true)
    header.setUint16(8, 8, true)
    header.setUint16(26, name.length, true)
    const entry = new DataView(new ArrayBuffer(46))
    entry.setUint32(0, 0x02014B50, true)
    entry.setUint16(10, 8, true)
    entry.setUint32(20, data.length, true)
    entry.setUint16(28, name.length, true)
    entry.setUint32(42, offset, true)
    local.push(new Uint8Array(header.buffer), name, data)
    central.push(new Uint8Array(entry.buffer), name)
    offset += 30 + name.length + data.length
  }
  const end = new DataView(new ArrayBuffer(22))
  end.setUint32(0, 0x06054B50, true)
  end.setUint16(10, central.length / 2, true)
  end.setUint32(16, offset, true)
  return new Uint8Array(Buffer.concat([...local, ...central, new Uint8Array(end.buffer)]))
}

/**
 * A workbook of the given sheets, each the XML of its `<sheetData>`.
 * Style 1 is a date, style 2 a date with a time, and style 3 a time.
 */
export function xlsxWorkbook(sheets: Record<string, string>, extra: Record<string, string | Uint8Array> = {}): Uint8Array<ArrayBuffer> {
  const names = Object.keys(sheets)
  const main = 'xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"'
  const relations = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
  return zipArchive({
    'xl/workbook.xml': `<workbook ${main} xmlns:r="${relations}"><sheets>${names.map((name, index) => `<sheet name="${name}" sheetId="${index + 1}" r:id="rId${index + 1}"/>`).join('')}</sheets></workbook>`,
    'xl/_rels/workbook.xml.rels': `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">${names.map((_, index) => `<Relationship Id="rId${index + 1}" Type="${relations}/worksheet" Target="worksheets/sheet${index + 1}.xml"/>`).join('')}<Relationship Id="s" Type="${relations}/sharedStrings" Target="/xl/sharedStrings.xml"/><Relationship Id="t" Type="${relations}/styles" Target="styles.xml"/></Relationships>`,
    'xl/sharedStrings.xml': `<sst ${main}><si><t>Part</t></si><si><r><t>Blue </t></r><r><t>bolt</t></r><rPh><t>guide</t></rPh></si></sst>`,
    'xl/styles.xml': `<styleSheet ${main}><numFmts><numFmt numFmtId="164" formatCode="yyyy\\-mm\\-dd hh:mm"/></numFmts><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="164"/><xf numFmtId="20"/></cellXfs></styleSheet>`,
    ...Object.fromEntries(Object.values(sheets).map((data, index) => [
      `xl/worksheets/sheet${index + 1}.xml`,
      `<worksheet ${main}><sheetData>${data}</sheetData></worksheet>`,
    ])),
    ...extra,
  })
}

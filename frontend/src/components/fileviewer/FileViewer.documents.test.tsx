// @vitest-environment jsdom
import type { FileNavigationTarget } from '~/lib/linkFragments'
import type { FileDisplayMode } from '~/stores/tab.types'
import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library'
import { createSignal } from 'solid-js'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { workerFile } from '~/api/workerRpc'
import { MAX_ARTIFACT_MARKUP_BYTES, MAX_ARTIFACT_ROWS } from '~/generated/contracts/artifacts'
import { platformBridgeFileSaveStubs } from '~/test-support/saveActionsMocks'
import { previewResp } from '~/test-support/workerRpcMocks'
import { xlsxWorkbook } from '~/test-support/xlsxFixture'
import { FileViewer } from './FileViewer'

vi.mock('~/api/workerRpc', () => ({
  workerArtifact: {
    listArtifacts: vi.fn(async () => ({ entries: [], nextCursor: '' })),
  },
  workerFile: {
    statFile: vi.fn(),
    readFile: vi.fn(),
  },
  workerGit: {
    readGitFile: vi.fn(),
  },
}))

vi.mock('~/context/PreferencesContext', () => ({
  usePreferences: () => ({
    revealAfterDownload: () => false,
    setRevealAfterDownload: () => {},
  }),
}))

vi.mock('~/api/platformBridge', () => ({
  desktopHub: () => null,
  isTauriApp: () => false,
  platformBridge: {
    revealInFileManager: () => Promise.resolve(),
    ...platformBridgeFileSaveStubs(),
  },
}))

vi.mock('~/components/artifacts/ArtifactPdf', () => ({
  ArtifactPdf: (props: { bytes: Uint8Array, title: string }) => (
    <div data-testid="pdf-view" data-size={props.bytes.length}>{props.title}</div>
  ),
}))

vi.mock('./TextFileView', () => ({
  TextFileView: (props: { content: Uint8Array, navigationTarget?: FileNavigationTarget }) => (
    <pre data-testid="text-view" data-target={props.navigationTarget?.nonce}>{new TextDecoder().decode(props.content)}</pre>
  ),
}))

function openFile(filePath: string, content: Uint8Array | string, options: { totalSize?: number, target?: FileNavigationTarget } = {}) {
  const bytes = typeof content === 'string'
    ? new TextEncoder().encode(content)
    : content
  vi.mocked(workerFile.readFile).mockResolvedValue(previewResp(bytes, options.totalSize ?? bytes.length, bytes))
  const [mode, setMode] = createSignal<FileDisplayMode>('render')
  render(() => (
    <FileViewer
      workerId="w1"
      filePath={filePath}
      displayMode={mode()}
      onDisplayModeChange={next => setMode(next as FileDisplayMode)}
      navigationTarget={options.target}
    />
  ))
}

describe('FileViewer documents', () => {
  afterEach(() => vi.clearAllMocks())

  it.each([
    ['/repo/parts.csv', 'Part,Count\nBolt,"1,200"\n'],
    ['/repo/parts.TSV', 'Part\tCount\nBolt\t1,200\n'],
  ])('opens %s as a table and returns to its source', async (path, source) => {
    openFile(path, source)
    expect(await screen.findByRole('columnheader', { name: 'Count' })).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: '1,200' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Side-by-Side View' })).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Source View' }))
    expect((await screen.findByTestId('text-view')).textContent).toBe(source)
    expect(screen.queryByRole('table')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Rendered View' }))
    expect(await screen.findByRole('table')).toBeInTheDocument()
  })

  it.each([
    ['above the row limit', `a\n${'1\n'.repeat(MAX_ARTIFACT_ROWS + 1)}`, undefined],
    ['with rows of different lengths', 'a,b\n1\n', undefined],
    ['that the read cut', 'a,b\n1,2\n', 5_000_000],
  ])('shows the text of a CSV file %s, and keeps the view buttons in place', async (_, source, totalSize) => {
    openFile('/repo/data.csv', source, totalSize === undefined
      ? {}
      : { totalSize })
    expect(await screen.findByTestId('text-view')).toBeInTheDocument()
    expect(screen.queryByRole('table')).toBeNull()
    expect(screen.getByRole('button', { name: 'Rendered View' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Source View' })).toBeEnabled()
  })

  it('opens the source of a CSV file for a link to a line', async () => {
    openFile('/repo/data.csv', 'a,b\n1,2\n', {
      target: { lineRange: { startLine: 2, endLine: 2 }, nonce: 7 },
    })
    expect(await screen.findByTestId('text-view')).toHaveAttribute('data-target', '7')
  })

  it('opens a PDF file as pages', async () => {
    openFile('/repo/manual.pdf', '%PDF-1.7')
    expect(await screen.findByTestId('pdf-view')).toHaveTextContent('manual.pdf')
    expect(screen.getByTestId('pdf-view')).toHaveAttribute('data-size', '8')
    expect(screen.queryByText('This file cannot be displayed inline.')).toBeNull()
  })

  it.each(['manual.pdf', 'parts.xlsx'])('offers the download of %s above the preview limit', async (name) => {
    openFile(`/repo/${name}`, new Uint8Array(), { totalSize: MAX_ARTIFACT_MARKUP_BYTES + 1 })
    expect(await screen.findByText('This file cannot be displayed inline.')).toBeInTheDocument()
    expect(screen.queryByTestId('pdf-view')).toBeNull()
  })

  it('opens an .xlsx file with a menu of its sheets', async () => {
    openFile('/repo/parts.xlsx', xlsxWorkbook({
      Stock: '<row r="1"><c r="A1" t="s"><v>0</v></c></row>',
      Orders: '<row r="1"><c r="A1" t="s"><v>1</v></c></row>',
      Notes: '',
    }))
    expect(await screen.findByRole('cell', { name: /Part/ })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Sheet' }))
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'Orders', hidden: true }))
    expect(await screen.findByRole('cell', { name: /Blue bolt/ })).toBeInTheDocument()
    expect(screen.queryByRole('cell', { name: /Part/ })).toBeNull()
    fireEvent.click(await screen.findByRole('menuitemradio', { name: 'Notes', hidden: true }))
    await waitFor(() => expect(screen.getByText('This sheet is empty.')).toBeInTheDocument())
  })

  it('states that a damaged .xlsx file has no preview', async () => {
    openFile('/repo/parts.xlsx', 'not a workbook')
    expect(await screen.findByText(/cannot preview this spreadsheet/)).toBeInTheDocument()
  })
})

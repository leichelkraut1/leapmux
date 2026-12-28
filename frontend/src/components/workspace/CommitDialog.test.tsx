import { create } from '@bufbuild/protobuf'
import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { workerGit } from '~/api/workerRpc'
import { showInfoToast } from '~/components/common/Toast'
import { GitCommitResponseSchema } from '~/generated/proto/leapmux/v1/git_pb'
import { CommitDialog } from './CommitDialog'

vi.mock('~/api/workerRpc', () => ({ workerGit: { gitCommit: vi.fn() } }))
vi.mock('~/components/common/Toast', () => ({ showInfoToast: vi.fn() }))

const gitCommit = vi.mocked(workerGit.gitCommit)

function mount() {
  const onCommitted = vi.fn()
  const onClose = vi.fn()
  render(() => (
    <CommitDialog
      workerId="w1"
      gitToplevel="/repo"
      branchName="fix"
      isWorktree={false}
      onCommitted={onCommitted}
      onClose={onClose}
    />
  ))
  return { onCommitted, onClose, submit: screen.getByRole('button', { name: 'Commit' }) }
}

describe('CommitDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('commits all changes with the message, then reports and closes', async () => {
    gitCommit.mockResolvedValue(create(GitCommitResponseSchema, { hash: '0123456789abcdef', subject: 'Fix login' }))
    const { onCommitted, onClose, submit } = mount()

    fireEvent.input(screen.getByLabelText('Commit message'), { target: { value: 'Fix login' } })
    fireEvent.click(submit)

    await waitFor(() => expect(onClose).toHaveBeenCalledOnce())
    expect(gitCommit.mock.calls[0]?.slice(0, 2)).toEqual(['w1', { path: '/repo', message: 'Fix login', stageAll: true }])
    expect(onCommitted).toHaveBeenCalledOnce()
    expect(showInfoToast).toHaveBeenCalledWith('Committed 0123456: Fix login')
  })

  it('commits only the staged changes when the checkbox is clear', async () => {
    gitCommit.mockResolvedValue(create(GitCommitResponseSchema, { hash: 'a', subject: 's' }))
    const { onClose, submit } = mount()

    fireEvent.click(screen.getByLabelText('Include all changes'))
    fireEvent.input(screen.getByLabelText('Commit message'), { target: { value: 's' } })
    fireEvent.click(submit)

    await waitFor(() => expect(onClose).toHaveBeenCalledOnce())
    expect(gitCommit.mock.calls[0]?.[1]).toMatchObject({ stageAll: false })
  })

  it('needs a message that is not blank', () => {
    const { submit } = mount()
    expect(submit).toBeDisabled()
    fireEvent.input(screen.getByLabelText('Commit message'), { target: { value: '  \n' } })
    expect(submit).toBeDisabled()
  })

  it('stays open with the error of Git and the message', async () => {
    gitCommit.mockRejectedValue(new Error('nothing to commit, working tree clean'))
    const { onCommitted, onClose, submit } = mount()

    fireEvent.input(screen.getByLabelText('Commit message'), { target: { value: 'Fix login' } })
    fireEvent.click(submit)

    expect(await screen.findByText('nothing to commit, working tree clean')).toBeInTheDocument()
    expect(screen.getByLabelText('Commit message')).toHaveValue('Fix login')
    expect(onClose).not.toHaveBeenCalled()
    expect(onCommitted).not.toHaveBeenCalled()
  })
})

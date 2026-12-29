import type { MessageInitShape } from '@bufbuild/protobuf'
import type { BranchRef } from './workspaceTabTree.model'
import { create } from '@bufbuild/protobuf'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { isTauriApp, openExternalUrl } from '~/api/platformBridge'
import { workerGit } from '~/api/workerRpc'
import { showInfoToast, showStickyWarnToast } from '~/components/common/Toast'
import { BranchGitStateSchema, GetGitWorkingTreeStateResponseSchema, GitPublicationState, InspectBranchDeletionResponseSchema, PushBranchResponseSchema } from '~/generated/proto/leapmux/v1/git_pb'
import { openPullRequest, pushBranch } from './branchRemoteActions'

vi.mock('~/api/workerRpc', () => ({ workerGit: { inspectBranchDeletion: vi.fn(), getGitWorkingTreeState: vi.fn(), pushBranch: vi.fn() } }))
vi.mock('~/api/platformBridge', () => ({ isTauriApp: vi.fn(), openExternalUrl: vi.fn() }))
const dismiss = vi.hoisted(() => vi.fn())
vi.mock('~/components/common/Toast', () => ({ showInfoToast: vi.fn(() => dismiss), showStickyWarnToast: vi.fn() }))

const ORIGIN = 'https://token@github.com/o/r.git'
const ref = {
  workspaceId: 'ws1',
  workerId: 'w1',
  gitToplevel: '/repo',
  isWorktree: false,
  branchName: 'fix',
  tabs: [{ workerId: 'w1' }, { workerId: 'w1', workingDir: '/repo/sub' }],
} as BranchRef

function inspected(gitState: MessageInitShape<typeof BranchGitStateSchema>) {
  vi.mocked(workerGit.inspectBranchDeletion).mockResolvedValue(create(InspectBranchDeletionResponseSchema, {
    branchName: 'fix',
    gitState: create(BranchGitStateSchema, gitState),
  }))
}

function setUserActivation(isActive: boolean) {
  vi.stubGlobal('navigator', { userActivation: { isActive } })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(isTauriApp).mockReturnValue(false)
  setUserActivation(true)
  vi.mocked(workerGit.getGitWorkingTreeState).mockResolvedValue(create(GetGitWorkingTreeStateResponseSchema))
  vi.mocked(workerGit.pushBranch).mockResolvedValue(create(PushBranchResponseSchema))
})

afterEach(() => vi.unstubAllGlobals())

describe('pushBranch', () => {
  it('pushes from the folder of an open tab and reports the result', async () => {
    inspected({ canPush: true, originExists: true })
    await pushBranch(ref)
    expect(vi.mocked(workerGit.pushBranch).mock.calls[0]?.slice(0, 2)).toEqual(['w1', { workingDir: '/repo/sub' }])
    // The first toast comes before any request, so a click has an answer at once.
    expect(vi.mocked(showInfoToast).mock.calls.map(call => call[0])).toEqual(['Checking the branch…', 'Pushing fix…', 'Pushed fix to origin'])
    expect(vi.mocked(showInfoToast).mock.invocationCallOrder[0]!).toBeLessThan(vi.mocked(workerGit.inspectBranchDeletion).mock.invocationCallOrder[0]!)
    // Once before the second toast, and once at the end.
    expect(dismiss).toHaveBeenCalledTimes(2)
  })

  // The Worker would commit these changes as "WIP". The inspection reports
  // none when it skips the working files, for example in a sparse checkout.
  it('stops on uncommitted changes that the inspection does not report', async () => {
    inspected({ canPush: true, originExists: true, hasUncommittedChanges: false })
    vi.mocked(workerGit.getGitWorkingTreeState).mockResolvedValue(create(GetGitWorkingTreeStateResponseSchema, { isDirty: true }))
    await pushBranch(ref)
    expect(workerGit.getGitWorkingTreeState).toHaveBeenCalledWith('w1', { path: '/repo/sub' })
    expect(workerGit.pushBranch).not.toHaveBeenCalled()
    expect(showStickyWarnToast).toHaveBeenCalledWith(expect.stringContaining('uncommitted changes'))
  })

  it('stops when Git cannot read the working files', async () => {
    inspected({ canPush: true, originExists: true })
    const failure = new Error('working-tree status is unavailable')
    vi.mocked(workerGit.getGitWorkingTreeState).mockRejectedValue(failure)
    await pushBranch(ref)
    expect(workerGit.pushBranch).not.toHaveBeenCalled()
    expect(showStickyWarnToast).toHaveBeenCalledWith('Could not push the branch', failure)
  })

  it('stops without an origin', async () => {
    inspected({})
    await pushBranch(ref)
    expect(workerGit.pushBranch).not.toHaveBeenCalled()
    expect(showStickyWarnToast).toHaveBeenCalledWith('This repository has no remote named origin.')
  })

  it('needs an open tab in the checkout', async () => {
    await pushBranch({ ...ref, tabs: [] })
    expect(workerGit.inspectBranchDeletion).not.toHaveBeenCalled()
    expect(showStickyWarnToast).toHaveBeenCalledWith(expect.stringContaining('Open a tab'))
  })

  it('reports a refused push and removes the progress toast', async () => {
    inspected({ canPush: true, originExists: true })
    const failure = new Error('rejected: non-fast-forward')
    vi.mocked(workerGit.pushBranch).mockRejectedValue(failure)
    await pushBranch(ref)
    expect(showStickyWarnToast).toHaveBeenCalledWith('Could not push the branch', failure)
    expect(dismiss).toHaveBeenCalledTimes(2)
  })
})

describe('openPullRequest', () => {
  it('opens the page of the pushed branch without the credentials', async () => {
    inspected({ publication: { destinationRef: 'refs/heads/me/fix', state: GitPublicationState.UP_TO_DATE } })
    await openPullRequest(ref, ORIGIN)
    expect(openExternalUrl).toHaveBeenCalledWith('https://github.com/o/r/compare/me/fix?expand=1')
    // Only the progress toast, which is gone again.
    expect(showInfoToast).toHaveBeenCalledExactlyOnceWith('Checking the branch…', undefined, { durationMs: 0 })
    expect(dismiss).toHaveBeenCalledOnce()
  })

  // A browser blocks `window.open` without a message after the click expires.
  it('offers a button when the inspection outlasts the click', async () => {
    inspected({ publication: { destinationRef: 'refs/heads/fix', state: GitPublicationState.UP_TO_DATE } })
    setUserActivation(false)
    await openPullRequest(ref, ORIGIN)
    expect(openExternalUrl).not.toHaveBeenCalled()
    expect(dismiss).toHaveBeenCalledOnce()
    const action = vi.mocked(showInfoToast).mock.lastCall?.[1]
    expect(action?.label).toBe('Open Page')
    action?.run()
    expect(openExternalUrl).toHaveBeenCalledExactlyOnceWith('https://github.com/o/r/compare/fix?expand=1')
  })

  it('opens the page in the desktop app however old the click is', async () => {
    inspected({ publication: { destinationRef: 'refs/heads/fix', state: GitPublicationState.UP_TO_DATE } })
    setUserActivation(false)
    vi.mocked(isTauriApp).mockReturnValue(true)
    await openPullRequest(ref, ORIGIN)
    expect(openExternalUrl).toHaveBeenCalledOnce()
  })

  it('asks for a push when origin has no copy of the branch', async () => {
    inspected({ publication: { destinationRef: 'refs/heads/fix', state: GitPublicationState.NOT_FETCHED } })
    await openPullRequest(ref, ORIGIN)
    expect(openExternalUrl).not.toHaveBeenCalled()
    expect(showStickyWarnToast).toHaveBeenCalledWith(expect.stringContaining('Push the branch first'))
  })

  it('opens the page and says so when the copy on origin differs', async () => {
    inspected({ publication: { destinationRef: 'refs/heads/fix', state: GitPublicationState.DIFFERENT } })
    await openPullRequest(ref, ORIGIN)
    expect(openExternalUrl).toHaveBeenCalledOnce()
    expect(vi.mocked(showInfoToast).mock.lastCall?.[0]).toContain('differ')
  })

  it('reports a failed inspection', async () => {
    const failure = new Error('offline')
    vi.mocked(workerGit.inspectBranchDeletion).mockRejectedValue(failure)
    await openPullRequest(ref, ORIGIN)
    expect(openExternalUrl).not.toHaveBeenCalled()
    expect(showStickyWarnToast).toHaveBeenCalledWith('Could not open the pull request page', failure)
    expect(dismiss).toHaveBeenCalledOnce()
  })
})

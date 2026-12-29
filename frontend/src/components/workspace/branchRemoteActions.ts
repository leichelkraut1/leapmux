import type { BranchRef } from './workspaceTabTree.model'
import { isTauriApp, openExternalUrl } from '~/api/platformBridge'
import { workerGit } from '~/api/workerRpc'
import { showInfoToast, showStickyWarnToast } from '~/components/common/Toast'
import { GitPublicationState } from '~/generated/proto/leapmux/v1/git_pb'
import { newPullRequestUrl } from './pullRequestUrl'

/** The branch on disk now, and its state against the refs of origin that Git fetched last. */
function inspectBranch(ref: BranchRef) {
  return workerGit.inspectBranchDeletion(ref.workerId, {
    path: ref.gitToplevel,
    ...(ref.checkoutPinId
      ? { checkoutPinId: ref.checkoutPinId }
      : {}),
  })
}

/**
 * Push the commits of the branch to origin.
 *
 * The Worker's push also commits every uncommitted change, with the message
 * `WIP`. The dialogs that delete a checkout say so on their button. The menu
 * item says only "Push", so it stops when there is something to commit.
 */
export async function pushBranch(ref: BranchRef): Promise<void> {
  // The Worker accepts only the exact folder of an open tab.
  const workingDir = ref.tabs.find(tab => tab.workerId === ref.workerId && tab.workingDir)?.workingDir
  if (!workingDir) {
    showStickyWarnToast('Open a tab in this checkout before you push its branch.')
    return
  }
  let dismissProgress = showInfoToast('Checking the branch…', undefined, { durationMs: 0 })
  try {
    const { branchName, gitState } = await inspectBranch(ref)
    if (!gitState?.canPush) {
      showStickyWarnToast(gitState?.originExists === false
        ? 'This repository has no remote named origin.'
        : 'Git cannot push this branch to origin.')
      return
    }
    // The inspection above reports no changes when it skips the working files,
    // for example in a sparse checkout. This reads the same Git status that
    // the Worker's push reads before it commits.
    const { isDirty } = await workerGit.getGitWorkingTreeState(ref.workerId, { path: workingDir })
    if (isDirty) {
      showStickyWarnToast('This checkout has uncommitted changes. Commit them before you push, or run git push in a terminal tab.')
      return
    }
    dismissProgress()
    dismissProgress = showInfoToast(`Pushing ${branchName}…`, undefined, { durationMs: 0 })
    // The Worker ends a push after a time limit of its own, which is longer
    // than the deadline of an RPC. A second push must not follow a lost reply.
    await workerGit.pushBranch(ref.workerId, { workingDir }, { waitWhileConnected: true, retryUnavailable: false })
    showInfoToast(`Pushed ${branchName} to origin`)
  }
  catch (err) {
    showStickyWarnToast('Could not push the branch', err)
  }
  finally {
    dismissProgress?.()
  }
}

/**
 * Open the page of the Git host that creates a pull request for the branch.
 *
 * The page knows only what origin has, so this stops when Git knows no copy of
 * the branch there. It never pushes by itself.
 *
 * A browser blocks a new tab without a message when the click is some seconds
 * old, and the inspection can take longer. The page then opens from a button in
 * a toast, because the click on that button is new. The desktop app has no such limit.
 */
export async function openPullRequest(ref: BranchRef, originUrl: string): Promise<void> {
  const dismissProgress = showInfoToast('Checking the branch…', undefined, { durationMs: 0 })
  try {
    const { branchName, gitState } = await inspectBranch(ref)
    const publication = gitState?.publication
    if (publication?.state === GitPublicationState.NOT_FETCHED) {
      showStickyWarnToast('Git finds no copy of this branch on origin. Push the branch first.')
      return
    }
    // A branch can have another name on origin.
    const url = newPullRequestUrl(originUrl, publication?.destinationRef.replace(/^refs\/heads\//, '') || branchName)
    if (!url) {
      showStickyWarnToast('LeapMux could not build the address of the pull request page.')
      return
    }
    if (publication?.state === GitPublicationState.DIFFERENT)
      showInfoToast('This branch and its copy on origin differ. Push your last commits to add them to the pull request.', undefined, { durationMs: 10_000 })
    if (!isTauriApp() && !navigator.userActivation.isActive) {
      showInfoToast(`The pull request page for ${branchName} is ready.`, {
        label: 'Open Page',
        run: () => void openExternalUrl(url),
      }, { durationMs: 30_000 })
      return
    }
    await openExternalUrl(url)
  }
  catch (err) {
    showStickyWarnToast('Could not open the pull request page', err)
  }
  finally {
    dismissProgress()
  }
}

import type { Component } from 'solid-js'
import { createSignal, Show } from 'solid-js'
import { workerGit } from '~/api/workerRpc'
import { showInfoToast } from '~/components/common/Toast'
import { WorkingTreeRows } from '~/components/common/WorkingTree'
import { DialogFormFooter, WorkerDialogShell } from '~/components/shell/WorkerDialogShell'
import { useDialogSubmit } from '~/hooks/useDialogSubmit'
import { errorText } from '~/styles/shared.css'
import * as styles from './CommitDialog.css'

interface CommitDialogProps {
  workerId: string
  gitToplevel: string
  branchName: string | null
  isWorktree: boolean
  onCommitted: () => void
  onClose: () => void
}

/** Commit the changes of one checkout with a message of the user. */
export const CommitDialog: Component<CommitDialogProps> = (props) => {
  const { pending, error, formHandler } = useDialogSubmit({ fallback: 'Could not commit' })
  const [message, setMessage] = createSignal('')
  const [includeAll, setIncludeAll] = createSignal(true)
  const submitDisabled = () => pending() || !message().trim()

  const handleSubmit = formHandler(submitDisabled, async () => {
    // Commit hooks can outlast the deadline of an RPC, and a second commit
    // must not follow a lost reply.
    const { hash, subject } = await workerGit.gitCommit(props.workerId, {
      path: props.gitToplevel,
      message: message(),
      stageAll: includeAll(),
    }, { waitWhileConnected: true, retryUnavailable: false })
    showInfoToast(`Committed ${hash.slice(0, 7)}: ${subject}`)
    props.onCommitted()
    props.onClose()
  })

  return (
    <WorkerDialogShell
      title="Commit"
      class={styles.dialog}
      submitting={pending()}
      // The error takes the place of the hint below, so the footer stays put.
      error={null}
      onSubmit={handleSubmit}
      onClose={props.onClose}
      compact
      footer={(
        <DialogFormFooter
          submitting={pending()}
          submitDisabled={submitDisabled()}
          submitLabel="Commit"
          submittingLabel="Committing…"
          onClose={props.onClose}
        />
      )}
    >
      <WorkingTreeRows
        isWorktree={props.isWorktree}
        name={props.branchName ?? 'No commits yet'}
        directory={props.gitToplevel}
        singleLine
      />
      <label>
        Commit message
        <textarea
          class={styles.message}
          value={message()}
          onInput={e => setMessage(e.currentTarget.value)}
        />
      </label>
      <label class={styles.checkboxRow}>
        <input
          type="checkbox"
          checked={includeAll()}
          onChange={e => setIncludeAll(e.currentTarget.checked)}
        />
        <span>Include all changes</span>
      </label>
      <div class={styles.note} aria-live="polite">
        <Show when={error()} fallback="This adds new files too. Clear the checkbox to commit only the staged changes.">
          <span class={errorText}>{error()}</span>
        </Show>
      </div>
    </WorkerDialogShell>
  )
}

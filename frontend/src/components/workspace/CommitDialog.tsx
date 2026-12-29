import type { Component } from 'solid-js'
import { createSignal, Show } from 'solid-js'
import { workerGit } from '~/api/workerRpc'
import { showInfoToast } from '~/components/common/Toast'
import { WorkingTreeRows } from '~/components/common/WorkingTree'
import { DialogFormFooter, WorkerDialogShell } from '~/components/shell/WorkerDialogShell'
import { useDialogSubmit } from '~/hooks/useDialogSubmit'
import { formatErrorMessage } from '~/lib/errors'
import { errorText } from '~/styles/shared.css'
import * as styles from './CommitDialog.css'

interface CommitDialogProps {
  workerId: string
  gitToplevel: string
  branchName: string | null
  isWorktree: boolean
  /** The paths that Git listed as changed when the dialog opened. Empty when nothing is known. */
  changedPaths: readonly string[]
  onCommitted: () => void
  onClose: () => void
}

const MAX_NAMED_PATHS = 3

function commitError(err: unknown): string {
  const text = formatErrorMessage(err, 'Could not commit')
  return /nothing to commit/i.test(text)
    ? 'There are no changes to commit.'
    : text
}

/** Commit the changes of one checkout with a message of the user. */
export const CommitDialog: Component<CommitDialogProps> = (props) => {
  const { pending, error, formHandler } = useDialogSubmit({ formatError: commitError })
  const [message, setMessage] = createSignal('')
  const [includeAll, setIncludeAll] = createSignal(true)
  let messageField: HTMLTextAreaElement | undefined

  const includeLabel = () => {
    const count = props.changedPaths.length
    return count === 0
      ? 'Include all changes'
      : `Include all changes (${count} ${count === 1 ? 'file' : 'files'})`
  }
  const hint = () => {
    const names = props.changedPaths.slice(0, MAX_NAMED_PATHS)
    const more = props.changedPaths.length - names.length
    const text = 'This adds new files too. Clear the checkbox to commit only the staged changes.'
    if (names.length === 0)
      return text
    return `${names.join(', ')}${more > 0 ? ` … and ${more} more` : ''}\n${text}`
  }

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
      initialFocus={() => messageField}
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
          ref={messageField}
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
        <span>{includeLabel()}</span>
      </label>
      <div class={styles.note} aria-live="polite">
        <Show when={error()} fallback={hint()}>
          <span class={errorText}>{error()}</span>
        </Show>
      </div>
    </WorkerDialogShell>
  )
}

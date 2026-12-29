import type { AgentProvider, UpdateAgentProviderResponse } from '~/generated/proto/leapmux/v1/agent_pb'
import { createSignal, Match, onMount, Switch } from 'solid-js'
import { workerAgent } from '~/api/workerRpc'
import { actionsFooter } from '~/components/common/actionsFooter.css'
import { agentProviderLabel } from '~/components/common/AgentProviderIcon'
import { Alert } from '~/components/common/Alert'
import { Dialog } from '~/components/common/Dialog'
import { Spinner } from '~/components/common/Spinner'
import { formatErrorMessage } from '~/lib/errors'
import { pluralize } from '~/lib/plural'
import * as styles from './Agents.css'

export interface AgentUpdateDialogProps {
  workerId: string
  workerName: string
  provider: AgentProvider
  onUpdated: () => void
  onClose: () => void
}

/** Updates one agent program on a Worker, then offers to restart its open chats. */
export function AgentUpdateDialog(props: AgentUpdateDialogProps) {
  const name = () => agentProviderLabel(props.provider)
  const [result, setResult] = createSignal<UpdateAgentProviderResponse>()
  const [error, setError] = createSignal<string>()
  const [restarting, setRestarting] = createSignal(false)
  const [restartSummary, setRestartSummary] = createSignal<string>()
  const chats = () => result()?.runningAgentIds ?? []
  const summary = ({ version, previousVersion }: UpdateAgentProviderResponse) => {
    const subject = `${name()} on ${props.workerName}`
    if (!version || !previousVersion)
      return `${subject} is up to date${version && ` (${version})`}.`
    return version === previousVersion
      ? `${subject} was already up to date (${version}).`
      : `${subject} is now ${version}. It was ${previousVersion}.`
  }

  onMount(async () => {
    try {
      setResult(await workerAgent.updateAgentProvider(
        props.workerId,
        { provider: props.provider },
        { waitWhileConnected: true, retryUnavailable: false },
      ))
      props.onUpdated()
    }
    catch (err) {
      setError(formatErrorMessage(err))
    }
  })

  // The Worker restarts an idle chat at once. It answers a request without an
  // approval with a question when the chat works, and that chat stays as it is.
  async function restartChats() {
    setRestarting(true)
    let restarted = 0
    let busy = 0
    let failed = 0
    let reason = ''
    for (const agentId of chats()) {
      try {
        const reply = await workerAgent.restartAgent(
          props.workerId,
          { agentId },
          { waitWhileConnected: true, retryUnavailable: false },
        )
        if (reply.result.case === 'restarted')
          restarted++
        else
          busy++
      }
      catch (err) {
        failed++
        reason ||= formatErrorMessage(err)
      }
    }
    setRestartSummary([
      `${pluralize(restarted, 'chat')} restarted.`,
      busy > 0 && `${pluralize(busy, 'chat')} still working, so not restarted.`,
      failed > 0 && `${pluralize(failed, 'chat')} could not restart: ${reason.replace(/\.$/, '')}.`,
      busy + failed > 0 && 'Use Restart Agent in the + menu of those chats.',
    ].filter(Boolean).join(' '))
    setRestarting(false)
  }

  return (
    <Dialog title={`Update ${name()}`} data-testid="agent-update-dialog" onClose={() => props.onClose()}>
      <section>
        <div class={styles.updateBody} aria-live="polite">
          <Switch>
            <Match when={error()}>
              {message => <Alert variant="danger" label="Update failed." class={styles.alertBlock}>{message()}</Alert>}
            </Match>
            <Match when={result()}>
              {done => (
                <>
                  <p>{summary(done())}</p>
                  <p class={styles.helpText}>
                    {restartSummary() ?? (chats().length > 0
                      ? 'Open chats keep their old version until they restart. A restart keeps the conversation, and skips chats that are working.'
                      : 'New chats use this version. If you have an open chat without messages, open a new one instead.')}
                  </p>
                </>
              )}
            </Match>
            <Match when={true}>
              <p class={styles.checkingInline}>
                <Spinner size="xs" />
                {`Updating ${name()} on ${props.workerName}. This can take a few minutes.`}
              </p>
            </Match>
          </Switch>
        </div>
      </section>
      <footer class={actionsFooter}>
        <button type="button" class="outline" onClick={() => props.onClose()}>Close</button>
        <button
          type="button"
          disabled={chats().length === 0 || restarting() || restartSummary() !== undefined}
          aria-busy={restarting()}
          onClick={() => void restartChats()}
        >
          Restart Open Chats
        </button>
      </footer>
    </Dialog>
  )
}

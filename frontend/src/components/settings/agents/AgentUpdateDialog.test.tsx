import { create } from '@bufbuild/protobuf'
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AgentProvider, RestartAgentResponseSchema, UpdateAgentProviderResponseSchema } from '~/generated/proto/leapmux/v1/agent_pb'
import { AgentUpdateDialog } from './AgentUpdateDialog'

const mocks = vi.hoisted(() => ({ update: vi.fn(), restart: vi.fn() }))

vi.mock('~/api/workerRpc', () => ({
  workerAgent: {
    updateAgentProvider: (...args: unknown[]) => mocks.update(...args),
    restartAgent: (...args: unknown[]) => mocks.restart(...args),
  },
}))

const restartButton = () => screen.getByRole<HTMLButtonElement>('button', { name: 'Restart Open Chats', hidden: true })

function open() {
  const onUpdated = vi.fn()
  render(() => (
    <AgentUpdateDialog
      workerId="w1"
      workerName="PC"
      provider={AgentProvider.CLAUDE_CODE}
      onUpdated={onUpdated}
      onClose={() => {}}
    />
  ))
  return onUpdated
}

describe('agentUpdateDialog', () => {
  beforeEach(() => {
    mocks.update.mockReset()
    mocks.restart.mockReset()
  })
  afterEach(cleanup)

  it('updates once, then restarts the idle chats and reports the busy and failed ones', async () => {
    mocks.update.mockResolvedValue(create(UpdateAgentProviderResponseSchema, {
      previousVersion: '2.1.322',
      version: '2.1.358',
      runningAgentIds: ['idle', 'busy', 'broken'],
    }))
    mocks.restart.mockImplementation(async (_worker: string, req: { agentId: string }) => {
      if (req.agentId === 'broken')
        throw new Error('gone')
      return create(RestartAgentResponseSchema, {
        result: req.agentId === 'idle'
          ? { case: 'restarted', value: {} }
          : { case: 'confirmationRequired', value: {} },
      })
    })
    const onUpdated = open()
    expect(restartButton().disabled).toBe(true)

    await screen.findByText('Claude Code on PC is now 2.1.358. It was 2.1.322.')
    expect(mocks.update).toHaveBeenCalledTimes(1)
    expect(onUpdated).toHaveBeenCalledTimes(1)
    expect(mocks.restart).not.toHaveBeenCalled()

    fireEvent.click(restartButton())
    await screen.findByText(/^1 chat restarted\. 1 chat still working, so not restarted\. 1 chat could not restart: gone\./)
    expect(mocks.restart.mock.calls.map(call => call[1])).toEqual([{ agentId: 'idle' }, { agentId: 'busy' }, { agentId: 'broken' }])
    expect(restartButton().disabled).toBe(true)
  })

  it.each([
    ['2.1.358', '2.1.358', 'Claude Code on PC was already up to date (2.1.358).'],
    ['', '2.1.358', 'Claude Code on PC is up to date (2.1.358).'],
    ['2.1.322', '', 'Claude Code on PC is up to date.'],
  ])('describes the versions %j and %j', async (previousVersion, version, text) => {
    mocks.update.mockResolvedValue(create(UpdateAgentProviderResponseSchema, { previousVersion, version }))
    open()
    await screen.findByText(text)
    screen.getByText(/^New chats use this version\./)
    expect(restartButton().disabled).toBe(true)
  })

  it('shows why an update failed', async () => {
    mocks.update.mockRejectedValue(new Error('exit status 1: no network'))
    const onUpdated = open()
    await waitFor(() => expect(screen.getByText(/no network/)).toBeTruthy())
    expect(onUpdated).not.toHaveBeenCalled()
    expect(restartButton().disabled).toBe(true)
  })
})

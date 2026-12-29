import { readFileSync, writeFileSync } from 'node:fs'
import { delimiter, join } from 'node:path'
import process from 'node:process'
import { expect } from '@playwright/test'
import { AgentProvider } from '../../../src/generated/proto/leapmux/v1/agent_pb'
import { claudeTest } from '../claude-fixtures'
import { openAgentViaAPI } from '../helpers/api'
import { sendNativeAnswer } from '../helpers/nativeConversation'
import { nativeStartupShellEnvironment } from '../helpers/nativeStartupWorker'
import { withNativeWorker } from '../helpers/nativeWorker'
import { writeNodeLauncher } from '../helpers/nodeLauncher'
import { inspectRoot } from '../helpers/restart'
import { createTestDirectory } from '../helpers/runDirectory'
import { hubSpawnEnv } from '../helpers/server'
import { agentTabs, expandSidebarSection, openWorkspace, sidebarSectionHeader } from '../helpers/ui'
import { waitForAgentStartupViaAPI } from '../helpers/workerTabs'
import { nativeLaunch } from './scenarios'

/** A `claude` that updates only its own version number, and starts the real program for everything else. */
function writeUpdatableClaude(directory: string, executable: string): void {
  const script = join(directory, 'claude.cjs')
  const version = join(directory, 'version')
  writeFileSync(version, '9.0.1')
  writeFileSync(script, `const fs=require('node:fs');
const {spawn}=require('node:child_process');
const args=process.argv.slice(2);
const version=${JSON.stringify(version)};
if(args[0]==='--version')console.log(fs.readFileSync(version,'utf8')+' (Claude Code)');
else if(args[0]==='update'){fs.writeFileSync(version,'9.0.2');console.log('Updated')}
else{
  const child=spawn(${JSON.stringify(executable)},args,{stdio:'inherit'});
  child.once('exit',code=>{process.exitCode=code??1});
  for(const signal of ['SIGTERM','SIGINT','SIGHUP'])process.on(signal,()=>child.kill(signal));
}
`)
  writeNodeLauncher(directory, 'claude', { node: process.execPath, script })
}

claudeTest('updates Claude Code from Preferences and restarts the open chats', async ({ native }) => {
  claudeTest.setTimeout(240_000)
  const { page, leapmuxServer, workspaceId } = native
  const bin = createTestDirectory('updatable-claude-')
  writeUpdatableClaude(bin, nativeLaunch(native).executable)
  const base = hubSpawnEnv(leapmuxServer.agentEnv)

  await withNativeWorker(leapmuxServer, {
    dataDirPrefix: 'update-agent-worker',
    workerName: 'Update Box',
    env: {
      ...nativeStartupShellEnvironment(createTestDirectory('updatable-claude-shell-'), bin, base),
      PATH: [bin, base.PATH].join(delimiter),
    },
  }, async (worker) => {
    const agentId = await openAgentViaAPI(worker.server, workspaceId)
    await waitForAgentStartupViaAPI(leapmuxServer.hubUrl, leapmuxServer.adminToken, worker.workerId, workspaceId)
    await openWorkspace(page, workspaceId)
    await agentTabs(page).last().click()
    await sendNativeAnswer(native, 'Remember the cobalt key.', 'Cobalt key recorded.')
    const before = await inspectRoot(worker.server, agentId)

    const workers = sidebarSectionHeader(page, 'workers')
    await expandSidebarSection(workers)
    const row = workers.locator('[data-testid="worker-row"]:visible').filter({ hasText: 'Update Box' }).first()
    await row.hover()
    await row.locator('button[aria-expanded]').click()
    await page.getByRole('menuitem', { name: 'Check Agents…' }).click()

    const claude = page.getByTestId(`agent-diagnostic-row-${AgentProvider.CLAUDE_CODE}`)
    await claude.getByRole('button', { name: 'Update', exact: true }).click({ timeout: 90_000 })

    const dialog = page.getByTestId('agent-update-dialog')
    const restart = dialog.getByRole('button', { name: 'Restart Open Chats' })
    // A trial hover waits for the end of the opening animation.
    await restart.hover({ trial: true })
    const place = await restart.boundingBox()
    // The versions are absent from the text when a slow shell misses the deadline of the version check.
    await expect(dialog).toContainText(/Claude Code on Update Box is (now 9\.0\.2|up to date)/, { timeout: 90_000 })
    expect(readFileSync(join(bin, 'version'), 'utf8')).toBe('9.0.2')
    await restart.click()
    await expect(dialog).toContainText('1 chat restarted.', { timeout: 60_000 })
    expect(await restart.boundingBox()).toEqual(place)
    expect((await inspectRoot(worker.server, agentId)).processInstanceId).not.toBe(before.processInstanceId)
  })
})

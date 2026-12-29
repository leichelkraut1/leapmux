import { expect } from '@playwright/test'
import { isResizeObserverLoopError } from '~/lib/ignorableErrorEvents'
import { test } from './fixtures'
import {
  hubRequest,
  listCustomizedHubSettingsViaAPI,
  openAgentViaAPI,
  resetHubSettingsViaAPI,
  TEST_ADMIN_PASSWORD,
  updateSettingViaAPI,
} from './helpers/api'
import { withCleanup } from './helpers/cleanup'
import { guestSessionViaAPI, removePersonViaAPI } from './helpers/guestSession'
import { withExtraClients } from './helpers/multiClient'
import { sayExactly, sendScriptedTurn } from './helpers/scriptedTurn'
import {
  appMenuTrigger,
  composerEditor,
  expectAssistantAnswer,
  expectUserMessage,
  loginViaToken,
  openSettingsAt,
  tabById,
  waitForAgentStarted,
} from './helpers/ui'

const GUEST_EMAIL = 'guest@example.com'
const SHARED_TITLE = 'Shared chat'
const PRIVATE_TITLE = 'Private chat'

test.describe('Sharing a chat by email', () => {
  test('an invited person uses the shared chat only, until the administrator takes it away', async ({
    page,
    browser,
    authenticatedEmptyWorkspace,
    leapmuxServer,
    modelScript,
  }) => {
    const { hubUrl, adminToken } = leapmuxServer
    const { workspaceId } = authenticatedEmptyWorkspace
    // The suite reset returns the setting to its default before the next test.
    await updateSettingViaAPI(hubUrl, adminToken, 'invited_people_only', 'true')

    const openChat = (title: string) => openAgentViaAPI(leapmuxServer, workspaceId, undefined, {
      title,
      optionValues: { permissionMode: 'default' },
    })
    const privateId = await openChat(PRIVATE_TITLE)
    const sharedId = await openChat(SHARED_TITLE)
    await tabById(page, privateId).click()
    await waitForAgentStarted(page)
    await sendScriptedTurn(page, modelScript, sayExactly('Only the owner reads this'))
    await tabById(page, sharedId).click()
    await waitForAgentStarted(page)
    await sendScriptedTurn(page, modelScript, sayExactly('Written before the share'))

    await withCleanup(() => withExtraClients(browser, leapmuxServer, 1, async ([guest]) => {
      const guestErrors: string[] = []
      guest.on('pageerror', error => guestErrors.push(error.stack ?? error.message))
      const dialog = await openSettingsAt(page, 'admin-people')
      const status = dialog.getByTestId('people-status')
      await dialog.getByLabel('Email address').fill(GUEST_EMAIL)
      await dialog.getByRole('button', { name: 'Add', exact: true }).click()
      await expect(status).toContainText(`${GUEST_EMAIL} can sign in now.`)

      // Invited, and no chat yet: the guest screen is empty.
      const guestToken = await guestSessionViaAPI(leapmuxServer, GUEST_EMAIL)
      await loginViaToken(guest, guestToken)
      await guest.goto('/')
      const rows = guest.getByTestId('shared-chat-row')
      await expect(guest.getByText(`Nothing is shared with ${GUEST_EMAIL} yet. New chats appear here by themselves.`)).toBeVisible()
      await expect(rows).toHaveCount(0)
      // A reload loses this mark, so it proves at the end that every change arrived live.
      await guest.evaluate(() => {
        (window as Window & { __noReload?: boolean }).__noReload = true
      })

      const access = dialog.getByTestId('chat-list').getByRole('checkbox', { name: new RegExp(`^${SHARED_TITLE},`) })
      await access.check()
      await expect(access).toHaveAttribute('aria-busy', 'false')
      await expect(rows).toHaveCount(1)
      await expect(rows).toContainText(SHARED_TITLE)
      await expect(guest.getByTestId('shared-shell')).toBeVisible()
      await expect(appMenuTrigger(guest)).toHaveCount(0)

      // The guest reads what came before, and the agent answers the guest.
      await expectAssistantAnswer(guest, { answer: /Written before the share/ })
      await waitForAgentStarted(guest)
      await expect(guest.getByTestId('composer-status-bar')).toHaveCount(0)
      // Enter alone sends for a guest.
      const guestTurn = { ...sayExactly('Hello to the guest'), sendKey: 'Enter' }
      await sendScriptedTurn(guest, modelScript, guestTurn)
      await expectUserMessage(guest, guestTurn.prompt)

      // The other chat stays out of the guest's screen, and the Hub refuses the guest the rest.
      await expect(rows).toHaveCount(1)
      await expect(guest.getByText(PRIVATE_TITLE)).toHaveCount(0)
      await expect(guest.getByText('Only the owner reads this')).toHaveCount(0)
      const refused = await hubRequest(hubUrl, 'WorkspaceService/ListWorkspaces', {}, { cookie: guestToken })
      expect(refused.status, 'the Hub refuses a guest the workspaces').toBe(403)

      await access.uncheck()
      await expect(rows).toHaveCount(0)
      await expect(guest.getByText(`Nothing is shared with ${GUEST_EMAIL} yet. New chats appear here by themselves.`)).toBeVisible()
      await expect(composerEditor(guest)).toHaveCount(0)
      await expect(guest.getByText('Written before the share').filter({ visible: true })).toHaveCount(0)

      // Remove the person while the chat is shared, as an administrator in a hurry does.
      await access.check()
      await expect(rows).toHaveCount(1)
      await expectAssistantAnswer(guest, { answer: /Hello to the guest/ })
      const person = dialog.getByTestId('person-row').filter({ hasText: GUEST_EMAIL })
      const remove = person.getByRole('button', { name: /Remove|Confirm/ })
      await remove.click()
      await remove.click()
      await expect(status).toContainText(`${GUEST_EMAIL} no longer has access.`)
      await expect(guest).toHaveURL(/\/login/)
      await expect(guest.getByText('You were signed out. If you cannot sign in again, ask the person who invited you.')).toBeVisible()
      await expect(rows).toHaveCount(0)
      const ended = await hubRequest(hubUrl, 'AuthService/GetCurrentUser', {}, { cookie: guestToken })
      expect(ended.status, 'the session of a removed person ends').toBe(401)
      expect(await guest.evaluate(() => (window as Window & { __noReload?: boolean }).__noReload)).toBe(true)
      expect(guestErrors.filter(message => !isResizeObserverLoopError(message))).toEqual([])
    }), () => removePersonViaAPI(leapmuxServer, GUEST_EMAIL))
  })

  test('the suite reset turns "Invited people only" off again', async ({ leapmuxServer }) => {
    const { hubUrl, adminToken, newuserToken, baselineHubSettings } = leapmuxServer
    const sharedOnly = async () => {
      const response = await hubRequest(hubUrl, 'AuthService/GetCurrentUser', {}, { cookie: newuserToken })
      const { sessionReport } = await response.json() as { sessionReport: { user: { sharedOnly?: boolean } } }
      return sessionReport.user.sharedOnly ?? false
    }
    expect(await sharedOnly()).toBe(false)
    await updateSettingViaAPI(hubUrl, adminToken, 'invited_people_only', 'true')
    expect(await sharedOnly()).toBe(true)

    await resetHubSettingsViaAPI(hubUrl, adminToken, { baseline: baselineHubSettings, password: TEST_ADMIN_PASSWORD })
    expect(await sharedOnly()).toBe(false)
    expect((await listCustomizedHubSettingsViaAPI(hubUrl, adminToken)).map(setting => setting.key)).not.toContain('invited_people_only')
  })
})

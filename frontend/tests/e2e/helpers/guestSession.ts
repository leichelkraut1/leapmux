import type { SuiteServerState } from './suiteServer'
import { callHub, elevateSessionViaAPI, loginViaAPI, TEST_ADMIN_PASSWORD } from './api'

/** The password that {@link guestSessionViaAPI} gives an invited person. */
const TEST_GUEST_PASSWORD = 'guest-password123'

/** One account, as People & Sharing lists it. */
export interface InvitedPerson {
  userId: string
  email?: string
}

/** The account with the address `email`, or undefined when no person has it. */
export async function findPersonViaAPI(server: Pick<SuiteServerState, 'hubUrl' | 'adminToken'>, email: string): Promise<InvitedPerson | undefined> {
  const { people = [] } = await callHub<{ people?: InvitedPerson[] }>(server.hubUrl, 'SharingService/ListPeople', {}, {
    cookie: server.adminToken,
    operation: `findPersonViaAPI(${email})`,
  })
  return people.find(person => person.email === email)
}

/**
 * Sign in as the invited person with the address `email`. Return the session cookie.
 *
 * An invited person has no password and signs in with Google, which no test can script. So the administrator sets a
 * password with the ordinary reset, and the person signs in with it. The session is the same as one from Google.
 */
export async function guestSessionViaAPI(server: Pick<SuiteServerState, 'hubUrl' | 'adminToken'>, email: string): Promise<string> {
  const { hubUrl, adminToken } = server
  const person = await findPersonViaAPI(server, email)
  if (!person)
    throw new Error(`guestSessionViaAPI: nobody with the address ${email} is invited.`)
  await elevateSessionViaAPI(hubUrl, adminToken, TEST_ADMIN_PASSWORD)
  const { username } = await callHub<{ username: string }>(hubUrl, 'AdminUserService/ResetPassword', {
    user: { id: person.userId },
    password: TEST_GUEST_PASSWORD,
  }, { cookie: adminToken, operation: `guestSessionViaAPI(${email})` })
  return loginViaAPI(hubUrl, username, TEST_GUEST_PASSWORD)
}

/** Remove the person with the address `email`, if a test left one behind. */
export async function removePersonViaAPI(server: Pick<SuiteServerState, 'hubUrl' | 'adminToken'>, email: string): Promise<void> {
  const person = await findPersonViaAPI(server, email)
  if (person) {
    await callHub(server.hubUrl, 'SharingService/RemovePerson', { userId: person.userId }, {
      cookie: server.adminToken,
      operation: `removePersonViaAPI(${email})`,
    })
  }
}

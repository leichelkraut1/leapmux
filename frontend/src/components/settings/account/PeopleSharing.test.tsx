import type { ShareableChat } from '~/stores/shareableChats.store'
import { Code, ConnectError } from '@connectrpc/connect'
import { fireEvent, render, screen, within } from '@solidjs/testing-library'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { clearShareableChats, requestShareTarget, setShareableChats } from '~/stores/shareableChats.store'
import { deferred, settle } from '~/test-support/async'
import { PeopleSharing } from './PeopleSharing'

const client = vi.hoisted(() => ({
  listPeople: vi.fn(),
  addPerson: vi.fn(),
  removePerson: vi.fn(),
  setChatAccess: vi.fn(),
}))
vi.mock('~/api/clients', () => ({ sharingClient: client }))
vi.mock('~/context/AuthContext', () => ({ useAuth: () => ({ user: () => ({ id: 'u-owner', username: 'owner', displayName: 'Rosa' }) }) }))

const owner = {
  userId: 'u-owner',
  email: 'you@example.com',
  isAdmin: true,
  emailVerified: true,
  hasSignedIn: true,
  agentIds: [],
}
const alice = {
  ...owner,
  userId: 'u-alice',
  email: 'alice@example.com',
  isAdmin: false,
  agentIds: ['login-bug'],
}
const bob = {
  ...alice,
  userId: 'u-bob',
  email: 'bob@example.com',
  agentIds: [],
}

function chat(agentId: string, title: string, extra: Partial<ShareableChat> = {}): ShareableChat {
  return {
    agentId,
    workerId: 'w-laptop',
    title,
    workerName: 'Laptop',
    workspaceId: 'ws-a',
    workspaceTitle: 'Workspace A',
    ...extra,
  }
}
const loginBug = chat('login-bug', 'Fix login bug')
const review = chat('review', 'PLC review', { workerId: 'w-desktop', workerName: 'Desktop' })

const rowOf = (email: string) => screen.getAllByTestId('person-row').find(row => row.textContent?.includes(email))!
const emails = () => screen.getAllByTestId('person-row').map(row => /\S+@example\.com/.exec(row.textContent ?? '')?.[0])
const box = (name: RegExp) => screen.getByRole('checkbox', { name })
const status = () => screen.getByTestId('people-status')

async function renderPage() {
  const view = render(() => <PeopleSharing />)
  await screen.findAllByTestId('person-row')
  return view
}

function removeTwice(email: string) {
  const button = within(rowOf(email)).getByRole('button', { name: /Remove/ })
  fireEvent.click(button)
  fireEvent.click(button)
}

beforeEach(() => {
  vi.resetAllMocks()
  client.listPeople.mockResolvedValue({ people: [owner, alice, bob] })
  client.setChatAccess.mockResolvedValue({})
  client.removePerson.mockResolvedValue({})
  clearShareableChats()
  // Copies: the store writes later names into the objects it was given.
  setShareableChats([{ ...loginBug }, { ...review }])
})

describe('PeopleSharing', () => {
  it('selects the first person who is not an administrator, and ticks their chats', async () => {
    await renderPage()

    expect(screen.getByText('Chats for alice@example.com')).toBeInTheDocument()
    expect(box(/Fix login bug/)).toBeChecked()
    expect(box(/PLC review/)).not.toBeChecked()
    // The Hub refuses to share with an administrator, or to remove one.
    expect(rowOf('you@example.com')).toHaveTextContent('Admin')
    expect(within(rowOf('you@example.com')).queryByRole('button')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'bob@example.com' }))
    expect(box(/Fix login bug/)).not.toBeChecked()
  })

  it('saves a tick at once and counts it', async () => {
    const save = deferred<object>()
    client.setChatAccess.mockReturnValue(save.promise)
    await renderPage()

    fireEvent.click(box(/PLC review/))

    expect(client.setChatAccess).toHaveBeenCalledExactlyOnceWith({
      userId: 'u-alice',
      workerId: 'w-desktop',
      agentId: 'review',
      allowed: true,
    })
    expect(box(/PLC review/)).toBeChecked()
    expect(box(/PLC review/)).toHaveAttribute('aria-busy', 'true')
    expect(rowOf('alice@example.com')).toHaveTextContent('Shared chats: 2')
    // A second tick waits for the save. The box stays enabled, because a disabled one drops the focus.
    box(/PLC review/).focus()
    fireEvent.click(box(/PLC review/))
    expect(client.setChatAccess).toHaveBeenCalledOnce()
    expect(box(/PLC review/)).toBeChecked()
    expect(box(/PLC review/)).toHaveFocus()
    // A save in flight belongs to that person's chat, not to the next person's.
    fireEvent.click(screen.getByRole('button', { name: 'bob@example.com' }))
    expect(box(/PLC review/)).toHaveAttribute('aria-busy', 'false')

    save.resolve({})
    await settle()
    fireEvent.click(screen.getByRole('button', { name: 'alice@example.com' }))
    expect(box(/PLC review/)).toHaveAttribute('aria-busy', 'false')
    expect(box(/PLC review/)).toBeChecked()
  })

  it.each([
    { name: /PLC review/, allowed: true },
    { name: /Fix login bug/, allowed: false },
  ])('takes a refused change back and says why (allowed: $allowed)', async ({ name, allowed }) => {
    client.setChatAccess.mockRejectedValue(new Error('the Hub refused'))
    await renderPage()

    fireEvent.click(box(name))
    await vi.waitFor(() => expect(status()).toHaveTextContent('the Hub refused'))

    expect(client.setChatAccess).toHaveBeenCalledWith(expect.objectContaining({ allowed }))
    expect((box(name) as HTMLInputElement).checked).toBe(!allowed)
    expect(rowOf('alice@example.com')).toHaveTextContent('Shared chats: 1')
  })

  it('adds a person at the end and selects them', async () => {
    client.addPerson.mockResolvedValue({ person: {
      ...bob,
      userId: 'u-carol',
      email: 'carol@example.com',
      hasSignedIn: false,
    } })
    await renderPage()

    const field = screen.getByRole('textbox', { name: 'Email address' })
    expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
    fireEvent.input(field, { target: { value: ' carol@example.com ' } })
    screen.getByRole('button', { name: 'Add' }).focus()
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    await screen.findByText('Chats for carol@example.com')
    expect(field).toHaveFocus()

    expect(client.addPerson).toHaveBeenCalledExactlyOnceWith({ email: 'carol@example.com' })
    expect(emails()).toEqual(['you@example.com', 'alice@example.com', 'bob@example.com', 'carol@example.com'])
    expect(field).toHaveValue('')
    expect(status().textContent).toBe(`carol@example.com can sign in now. LeapMux sends no email, so give them this address: ${location.origin}`)
  })

  it('keeps the address after a refusal, and does not duplicate a known person', async () => {
    client.addPerson.mockRejectedValueOnce(new Error('This person is already an administrator.'))
    client.addPerson.mockResolvedValueOnce({ person: bob })
    await renderPage()
    const field = screen.getByRole('textbox', { name: 'Email address' })

    fireEvent.input(field, { target: { value: 'bob@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    await vi.waitFor(() => expect(status()).toHaveTextContent('This person is already an administrator.'))
    expect(field).toHaveValue('bob@example.com')

    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    await screen.findByText('Chats for bob@example.com')
    expect(emails()).toEqual(['you@example.com', 'alice@example.com', 'bob@example.com'])
    expect(status().textContent).toBe('bob@example.com already has access.')
  })

  it('says that an address is not valid', async () => {
    client.addPerson.mockRejectedValue(new ConnectError('must be an email', Code.InvalidArgument))
    await renderPage()
    fireEvent.input(screen.getByRole('textbox', { name: 'Email address' }), { target: { value: 'bob@' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    await vi.waitFor(() => expect(status().textContent).toBe('This is not a valid email address.'))
  })

  it.each([
    { label: 'fetch failed', error: ConnectError.from(new TypeError('Failed to fetch')) },
    { label: 'the Hub is away', error: new ConnectError('upstream', Code.Unavailable) },
  ])('names the connection when a change did not reach the Hub ($label)', async ({ error }) => {
    client.setChatAccess.mockRejectedValue(error)
    await renderPage()
    fireEvent.click(box(/PLC review/))
    await vi.waitFor(() => expect(status().textContent).toBe('Failed to save the change. Check the connection.'))
  })

  // The rows beneath a removed person carry Remove buttons. A list that closed
  // the gap would put the next person's button under the same pointer.
  it('keeps the row of a removed person, and puts them back in it', async () => {
    await renderPage()

    within(rowOf('alice@example.com')).getByRole('button', { name: 'Remove alice@example.com' }).focus()
    removeTwice('alice@example.com')
    await vi.waitFor(() => expect(rowOf('alice@example.com')).toHaveTextContent('Removed'))

    expect(screen.getByRole('list', { name: 'People' })).toHaveFocus()
    expect(client.removePerson).toHaveBeenCalledExactlyOnceWith({ userId: 'u-alice' })
    expect(emails()).toEqual(['you@example.com', 'alice@example.com', 'bob@example.com'])
    expect(within(rowOf('alice@example.com')).queryByRole('button')).not.toBeInTheDocument()
    expect(box(/Fix login bug/)).toBeDisabled()

    client.addPerson.mockResolvedValue({ person: {
      ...alice,
      userId: 'u-alice-2',
      agentIds: [],
    } })
    fireEvent.input(screen.getByRole('textbox', { name: 'Email address' }), { target: { value: 'alice@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    await screen.findByText('Chats for alice@example.com')
    expect(emails()).toEqual(['you@example.com', 'alice@example.com', 'bob@example.com'])
    expect(box(/Fix login bug/)).not.toBeChecked()
  })

  it('keeps the person when the removal fails', async () => {
    client.removePerson.mockRejectedValue(new Error('the Hub refused'))
    await renderPage()
    removeTwice('alice@example.com')
    await vi.waitFor(() => expect(status()).toHaveTextContent('the Hub refused'))
    expect(within(rowOf('alice@example.com')).getByRole('button', { name: /Remove/ })).toBeEnabled()
  })

  it('shows the sentence of the Hub without its error code', async () => {
    client.setChatAccess.mockRejectedValue(new ConnectError('An account was never verified.', Code.FailedPrecondition))
    await renderPage()
    fireEvent.click(box(/PLC review/))
    await vi.waitFor(() => expect(status().textContent).toBe('An account was never verified.'))
  })

  it('marks an account whose email nobody proved', async () => {
    client.listPeople.mockResolvedValue({ people: [alice, { ...bob, emailVerified: false }] })
    await renderPage()
    expect(screen.getByRole('button', { name: 'Unverified: bob@example.com' })).toBeInTheDocument()
    expect(rowOf('alice@example.com')).not.toHaveTextContent('Unverified')
  })

  it('names an account that has no email', async () => {
    client.listPeople.mockResolvedValue({ people: [{ ...bob, userId: 'abcdefghijkl', email: '' }] })
    await renderPage()
    expect(screen.getByText('Chats for No email (abcdefgh)')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove No email (abcdefgh)' })).toBeInTheDocument()
  })

  it('names your own account when it has no email', async () => {
    client.listPeople.mockResolvedValue({ people: [{ ...owner, email: '' }, alice] })
    await renderPage()
    expect(screen.getAllByTestId('person-row')[0]).toHaveTextContent('Rosa (You)')
  })

  it('shows placeholders while the lists load, and says when the people do not', async () => {
    clearShareableChats()
    const people = deferred<never>()
    client.listPeople.mockReturnValue(people.promise)
    render(() => <PeopleSharing />)

    for (const list of ['people-list', 'chat-list'])
      expect(within(screen.getByTestId(list)).getAllByRole('status', { name: 'Loading' })).toHaveLength(3)

    people.reject(new Error('the Hub is not reachable'))
    await vi.waitFor(() => expect(status()).toHaveTextContent('the Hub is not reachable'))
    expect(screen.getByTestId('people-list')).toHaveTextContent('Try Again')
    fireEvent.input(screen.getByRole('textbox', { name: 'Email address' }), { target: { value: 'carol@example.com' } })
    expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()

    client.listPeople.mockResolvedValue({ people: [owner, alice] })
    fireEvent.click(screen.getByRole('button', { name: 'Try Again' }))
    await screen.findByText('alice@example.com')
    expect(status().textContent).toBe('')
  })

  it('lists the chats of the selected person first, and moves none on a tick', async () => {
    setShareableChats([{ ...review }, { ...loginBug }, chat('other', 'Other', { workspaceId: 'ws-b', workspaceTitle: 'Workspace B' })])
    await renderPage()
    const lines = () => [...screen.getByTestId('chat-list').children].map(row => row.textContent)
    const forAlice = ['Shared', 'Fix login bugLaptop', 'Workspace A', 'PLC reviewDesktop', 'Workspace B', 'OtherLaptop']
    expect(lines()).toEqual(forAlice)

    fireEvent.click(box(/Fix login bug/))
    fireEvent.click(box(/PLC review/))
    await settle()
    expect(lines()).toEqual(forAlice)

    fireEvent.click(screen.getByRole('button', { name: 'bob@example.com' }))
    expect(lines()).toEqual(['Workspace A', 'PLC reviewDesktop', 'Fix login bugLaptop', 'Workspace B', 'OtherLaptop'])
    fireEvent.click(screen.getByRole('button', { name: 'alice@example.com' }))
    expect(lines()).toEqual(['Shared', 'PLC reviewDesktop', 'Workspace A', 'Fix login bugLaptop', 'Workspace B', 'OtherLaptop'])
  })

  it('keeps the order of the chats while they change', async () => {
    await renderPage()
    const first = box(/Fix login bug/)

    setShareableChats([
      chat('new', 'New chat'),
      { ...review, title: 'PLC review, part 2' },
    ])

    expect(screen.getAllByRole('checkbox').map(input => input.getAttribute('aria-label'))).toEqual([
      'Fix login bug, Laptop',
      'PLC review, part 2, Desktop',
      'New chat, Laptop',
    ])
    expect(first).toBeInTheDocument()
    expect(first).toBeDisabled()
    expect(first.closest('label')).toHaveTextContent('Closed')
  })

  // A row that comes or goes above a checkbox puts another chat under the pointer.
  it('moves no row when a name changes under a filter, and adds a new match at the end', async () => {
    setShareableChats([chat('first', 'Agent'), { ...loginBug }, { ...review }])
    await renderPage()
    const names = () => screen.getAllByRole('checkbox').map(input => input.getAttribute('aria-label'))
    fireEvent.input(screen.getByRole('searchbox', { name: 'Filter Chats' }), { target: { value: 'login' } })
    const match = box(/Fix login bug/)

    setShareableChats([chat('first', 'Login page'), { ...loginBug }, { ...review }])
    expect(names()).toEqual(['Fix login bug, Laptop', 'Login page, Laptop'])
    setShareableChats([chat('first', 'Login page'), { ...loginBug, title: 'Done' }, { ...review }])
    expect(names()).toEqual(['Done, Laptop', 'Login page, Laptop'])
    expect(box(/Done/)).toBe(match)

    // Typing again starts a new list: the chats of the person, and then the order of the page.
    fireEvent.input(screen.getByRole('searchbox', { name: 'Filter Chats' }), { target: { value: '' } })
    expect(names()).toEqual(['Done, Laptop', 'Login page, Laptop', 'PLC review, Desktop'])
  })

  it('keeps the headings when a chat moves to another workspace', async () => {
    await renderPage()
    const lines = () => [...screen.getByTestId('chat-list').children].map(row => row.textContent)
    const before = lines()
    setShareableChats([{ ...loginBug }, { ...review, workspaceId: 'ws-b', workspaceTitle: 'Workspace B' }])
    expect(lines()).toEqual(before)
  })

  it('filters by chat, PC and workspace', async () => {
    await renderPage()
    const filter = screen.getByRole('searchbox', { name: 'Filter Chats' })

    fireEvent.input(filter, { target: { value: 'desk' } })
    expect(screen.getAllByRole('checkbox')).toHaveLength(1)
    expect(box(/PLC review/)).toBeInTheDocument()
    fireEvent.input(filter, { target: { value: 'workspace a' } })
    expect(screen.getAllByRole('checkbox')).toHaveLength(2)
    fireEvent.input(filter, { target: { value: 'nothing' } })
    expect(screen.getByTestId('chat-list')).toHaveTextContent('No chats match.')
  })

  it('opens on the shared chat alone, even beside one with the same name', async () => {
    setShareableChats([{ ...loginBug }, chat('login-bug-2', 'Fix login bug', { workerName: 'Desktop' })])
    requestShareTarget('login-bug-2')
    await renderPage()

    const filter = screen.getByRole('searchbox', { name: 'Filter Chats' })
    expect(filter).toHaveValue('Fix login bug')
    expect(screen.getAllByRole('checkbox')).toHaveLength(1)
    expect(box(/Fix login bug, Desktop/)).toBeInTheDocument()

    fireEvent.input(filter, { target: { value: '' } })
    expect(screen.getAllByRole('checkbox')).toHaveLength(2)
  })

  it('shows who has the chat that "Share…" opened, until the filter changes', async () => {
    requestShareTarget('login-bug')
    await renderPage()
    expect(rowOf('alice@example.com')).toHaveTextContent('Has this chat')
    expect(rowOf('bob@example.com')).not.toHaveTextContent('Has this chat')
    expect(screen.getByTestId('people-list')).not.toHaveTextContent('Shared chats:')

    fireEvent.input(screen.getByRole('searchbox', { name: 'Filter Chats' }), { target: { value: '' } })
    expect(rowOf('bob@example.com')).toHaveTextContent('Shared chats: 0')
  })
})

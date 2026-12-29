import type { Component } from 'solid-js'
import type { StatusMessage } from '~/components/common/StatusLine'
import type { SharingPerson } from '~/generated/proto/leapmux/v1/sharing_pb'
import type { ShareableChat } from '~/stores/shareableChats.store'
import { Code, ConnectError } from '@connectrpc/connect'
import { createEffect, createMemo, createSignal, For, onMount, Show, untrack } from 'solid-js'
import { createStore, produce } from 'solid-js/store'
import { sharingClient } from '~/api/clients'
import { ClippedText } from '~/components/common/ClippedText'
import { ConfirmButton } from '~/components/common/ConfirmButton'
import { StatusLine } from '~/components/common/StatusLine'
import { useAuth } from '~/context/AuthContext'
import { formatErrorMessage } from '~/lib/errors'
import { shareableChats, takeShareTarget } from '~/stores/shareableChats.store'
import { srOnly } from '~/styles/shared.css'
import * as styles from './PeopleSharing.css'

interface PersonRow {
  userId: string
  email: string
  isAdmin: boolean
  unverified: boolean
  agentIds: string[]
  removed: boolean
}

interface ChatRow extends ShareableChat {
  /** The chat closed while the page was open. */
  closed: boolean
}

const SKELETON_ROWS = [0, 1, 2]

function personRow(person: SharingPerson): PersonRow {
  return {
    userId: person.userId,
    email: person.email,
    isAdmin: person.isAdmin,
    unverified: person.email !== '' && !person.emailVerified,
    agentIds: [...person.agentIds],
    removed: false,
  }
}

/** A request that never reached the Hub: `fetch` rejects with a TypeError, whose text differs in each browser. */
function isUnreachable(err: unknown): boolean {
  return err instanceof TypeError
    || (err instanceof ConnectError && (err.code === Code.Unavailable || err.cause instanceof TypeError))
}

/** The sentence of the Hub without the error code that Connect puts before it. */
function errorText(err: unknown, fallback: string): string {
  if (isUnreachable(err))
    return `${fallback}. Check the connection.`
  return err instanceof ConnectError
    ? err.rawMessage
    : formatErrorMessage(err, fallback)
}

const SkeletonRows: Component = () => (
  <For each={SKELETON_ROWS}>
    {() => (
      <li class={styles.emptyRow}>
        <div role="status" class="skeleton line" aria-label="Loading" />
      </li>
    )}
  </For>
)

/**
 * Who can sign in, and which chats each person can use. Administrators only.
 *
 * Both lists keep their order while the page is open. A row that ends (a
 * removed person, a closed chat) stays in its place and says so, because the
 * rows beneath it carry buttons, and a button must not move under a click.
 */
export const PeopleSharing: Component = () => {
  const auth = useAuth()
  const [people, setPeople] = createStore<PersonRow[]>([])
  const [loadState, setLoadState] = createSignal<'loading' | 'ready' | 'failed'>('loading')
  const [message, setMessage] = createSignal<StatusMessage | null>(null)
  const [email, setEmail] = createSignal('')
  const [adding, setAdding] = createSignal(false)
  const [removing, setRemoving] = createSignal<string | null>(null)
  const [selectedId, setSelectedId] = createSignal<string | null>(null)
  /** The `userId agentId` pairs whose write is in flight. */
  const [saving, setSaving] = createSignal<ReadonlySet<string>>(new Set())

  const selected = createMemo(() =>
    people.find(person => person.userId === selectedId() && !person.removed && !person.isAdmin))

  let emailField!: HTMLInputElement
  let addButton!: HTMLButtonElement
  let peopleList!: HTMLUListElement
  let peoplePane!: HTMLElement
  let chatPane!: HTMLElement

  /** An account made with a username alone has no email, and its row still removes it. */
  const personName = (person: PersonRow): string => {
    if (person.email)
      return person.email
    const me = auth.user()
    return me?.id === person.userId
      ? `${me.displayName || me.username} (You)`
      : `No email (${person.userId.slice(0, 8)})`
  }

  const report = (type: StatusMessage['type'], text: string) => setMessage({ type, text })

  const load = async () => {
    setLoadState('loading')
    setMessage(null)
    try {
      const { people: loaded } = await sharingClient.listPeople({})
      setPeople(loaded.map(personRow))
      setSelectedId(loaded.find(person => !person.isAdmin)?.userId ?? null)
      setLoadState('ready')
    }
    catch (err) {
      report('error', errorText(err, 'Failed to load the people'))
      setLoadState('failed')
    }
  }
  onMount(() => void load())

  const add = async (event: Event) => {
    event.preventDefault()
    const address = email().trim()
    if (address === '' || adding() || loadState() !== 'ready')
      return
    setAdding(true)
    setMessage(null)
    try {
      const { person } = await sharingClient.addPerson({ email: address })
      if (!person)
        return
      const known = people.findIndex(row => row.userId === person.userId || row.email === person.email)
      setPeople(known === -1
        ? people.length
        : known, personRow(person))
      setSelectedId(person.userId)
      // An empty field disables Add, and a disabled button drops the focus.
      if (document.activeElement === addButton)
        emailField.focus()
      setEmail('')
      report('success', person.hasSignedIn
        ? `${person.email} already has access.`
        : `${person.email} can sign in now. LeapMux sends no email, so give them this address: ${location.origin}`)
    }
    catch (err) {
      report('error', err instanceof ConnectError && err.code === Code.InvalidArgument
        ? 'This is not a valid email address.'
        : errorText(err, 'Failed to add the person'))
    }
    finally {
      setAdding(false)
    }
  }

  const remove = async (person: PersonRow) => {
    const { userId } = person
    setRemoving(userId)
    setMessage(null)
    try {
      await sharingClient.removePerson({ userId })
      // The row loses its button, and the focus with it.
      if (peopleList.contains(document.activeElement))
        peopleList.focus({ preventScroll: true })
      setPeople(row => row.userId === userId, 'removed', true)
      report('success', `${personName(person)} no longer has access.`)
    }
    catch (err) {
      report('error', errorText(err, 'Failed to remove the person'))
    }
    finally {
      setRemoving(null)
    }
  }

  const setShared = (userId: string, agentId: string, shared: boolean) => {
    setPeople(row => row.userId === userId, 'agentIds', ids => shared
      ? [...ids.filter(id => id !== agentId), agentId]
      : ids.filter(id => id !== agentId))
  }

  const savingKey = (userId: string, agentId: string) => `${userId} ${agentId}`
  const isSaving = (chat: ChatRow) => saving().has(savingKey(selectedId() ?? '', chat.agentId))

  const setAccess = async (person: PersonRow, chat: ChatRow, allowed: boolean) => {
    const { userId } = person
    const { agentId, workerId } = chat
    const key = savingKey(userId, agentId)
    setSaving(keys => new Set(keys).add(key))
    setMessage(null)
    setShared(userId, agentId, allowed)
    try {
      await sharingClient.setChatAccess({
        userId,
        workerId,
        agentId,
        allowed,
      })
    }
    catch (err) {
      setShared(userId, agentId, !allowed)
      report('error', errorText(err, 'Failed to save the change'))
    }
    finally {
      setSaving((keys) => {
        const next = new Set(keys)
        next.delete(key)
        return next
      })
    }
  }

  // First-seen order and workspace: a chat that opens later goes to the end, and one that moves
  // keeps its heading. Only the names in a row change.
  const [chats, setChats] = createStore<ChatRow[]>([])
  createEffect(() => {
    const live = new Map(shareableChats.chats.map(chat => [chat.agentId, { ...chat }]))
    untrack(() => setChats(produce((rows) => {
      for (const row of rows) {
        const { workspaceId, workspaceTitle } = row
        Object.assign(row, live.get(row.agentId), { workspaceId, workspaceTitle, closed: !live.has(row.agentId) })
        live.delete(row.agentId)
      }
      for (const chat of live.values())
        rows.push({ ...chat, closed: false })
    })))
  })

  // "Share…" in a tab's menu opens this page on that chat. The filter shows its
  // name, and the id decides the match until the user types, because two chats
  // can have one name.
  const requested = takeShareTarget()
  const requestedChat = shareableChats.chats.find(chat => chat.agentId === requested)
  const [targetId, setTargetId] = createSignal(requestedChat?.agentId)
  const [filter, setFilter] = createSignal(requestedChat?.title ?? '')

  // Only the user removes a row, by typing. A name that changes under the same filter can add its
  // row at the end, and takes none away, so no checkbox moves under a click. For the same reason,
  // the chats that the selected person has come first as they were at the selection, and a tick
  // moves none.
  interface Shown { target: string | undefined, query: string, person: string | null, shared: number, rows: ChatRow[] }
  const shown = createMemo<Shown>((prev) => {
    const target = targetId()
    const query = filter().trim().toLowerCase()
    const person = selectedId()
    const matching = chats.filter(chat => target === undefined
      ? [chat.title, chat.workerName, chat.workspaceTitle].some(text => text.toLowerCase().includes(query))
      : chat.agentId === target)
    if (prev.target === target && prev.query === query && prev.person === person)
      return { ...prev, rows: [...prev.rows, ...matching.filter(chat => !prev.rows.includes(chat))] }
    const ids = new Set(untrack(() => [...people.find(row => row.userId === person)?.agentIds ?? []]))
    const has = (chat: ChatRow) => ids.has(chat.agentId)
    const shared = matching.filter(has)
    return { target, query, person, shared: shared.length, rows: [...shared, ...matching.filter(chat => !has(chat))] }
  }, { target: undefined, query: '', person: null, shared: 0, rows: [] })
  const shownChats = () => shown().rows
  /** The heading above a row, or undefined when the row continues the group above it. */
  const headingAt = (index: number): string | undefined => {
    const { rows, shared } = shown()
    if (index < shared) {
      return index === 0
        ? 'Shared'
        : undefined
    }
    return index === shared || rows[index - 1]?.workspaceId !== rows[index]?.workspaceId
      ? rows[index]?.workspaceTitle
      : undefined
  }

  // "Share…" is about the chats, and in one column they start below the people.
  let revealed = requestedChat === undefined
  createEffect(() => {
    if (revealed || loadState() !== 'ready' || !shareableChats.ready)
      return
    revealed = true
    if (chatPane.getBoundingClientRect().top >= peoplePane.getBoundingClientRect().bottom)
      chatPane.scrollIntoView({ block: 'nearest' })
  })

  return (
    <div class={styles.page} data-testid="people-sharing">
      <form class={styles.addRow} onSubmit={add} noValidate>
        <input
          ref={emailField}
          type="email"
          class={styles.field}
          aria-label="Email address"
          placeholder="Email address"
          autocomplete="off"
          value={email()}
          onInput={e => setEmail(e.currentTarget.value)}
        />
        <button
          ref={addButton}
          type="submit"
          aria-busy={adding()}
          disabled={loadState() !== 'ready' || email().trim() === ''}
        >
          Add
        </button>
      </form>
      <div class={styles.status} aria-live="polite" data-testid="people-status">
        <StatusLine message={message()} />
      </div>
      <div class={styles.panes}>
        <section ref={peoplePane} class={styles.pane}>
          <h4 class={styles.paneTitle}>People</h4>
          <div class={styles.paneHint}>Select a person to choose their chats.</div>
          <ul ref={peopleList} class={styles.peopleList} data-testid="people-list" aria-label="People" tabIndex={-1}>
            <Show when={loadState() === 'loading'}>
              <SkeletonRows />
            </Show>
            <Show when={loadState() === 'failed'}>
              <li class={styles.emptyRow}>
                <button type="button" class={`small outline ${styles.retryButton}`} onClick={() => void load()}>Try Again</button>
              </li>
            </Show>
            <For each={people}>
              {person => (
                <li
                  class={styles.personRow}
                  classList={{ [styles.personRowSelected]: selected()?.userId === person.userId }}
                  data-testid="person-row"
                >
                  <Show
                    when={!person.isAdmin && !person.removed}
                    fallback={(
                      <>
                        <ClippedText class={styles.personName} text={personName(person)} />
                        <span class={styles.personNote}>
                          {person.removed
                            ? 'Removed'
                            : 'Admin'}
                        </span>
                      </>
                    )}
                  >
                    <button
                      type="button"
                      class={`${styles.personButton} ${styles.personName}`}
                      aria-pressed={selected()?.userId === person.userId}
                      onClick={() => setSelectedId(person.userId)}
                    >
                      {/* First, because a long address is cut at its end. */}
                      <ClippedText
                        text={person.unverified
                          ? `Unverified: ${person.email}`
                          : personName(person)}
                      />
                    </button>
                    <span class={styles.count}>
                      <Show
                        when={targetId()}
                        fallback={(
                          <>
                            <span class={srOnly}>{'Shared chats: '}</span>
                            {person.agentIds.length}
                          </>
                        )}
                      >
                        {agentId => (
                          <Show when={person.agentIds.includes(agentId())}>
                            <span aria-hidden="true">Shared</span>
                            <span class={srOnly}>Has this chat</span>
                          </Show>
                        )}
                      </Show>
                    </span>
                    <ConfirmButton
                      class={`small outline ${styles.removeButton}`}
                      aria-disabled={removing() !== null}
                      tooltip={`Remove ${personName(person)}`}
                      confirmTooltip={`Confirm removing ${personName(person)}`}
                      onClick={() => void remove(person)}
                    >
                      Remove
                    </ConfirmButton>
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </section>
        <section ref={chatPane} class={styles.pane}>
          <h4 class={styles.paneTitle}>
            <ClippedText
              text={selected()
                ? `Chats for ${personName(selected()!)}`
                : 'Chats'}
            />
          </h4>
          <input
            type="search"
            class={styles.filter}
            aria-label="Filter Chats"
            placeholder="Filter…"
            value={filter()}
            onInput={(e) => {
              setTargetId(undefined)
              setFilter(e.currentTarget.value)
            }}
          />
          <ul class={styles.list} data-testid="chat-list" aria-label="Chats">
            <Show when={!shareableChats.ready}>
              <SkeletonRows />
            </Show>
            <Show when={shareableChats.ready && shownChats().length === 0}>
              <li class={styles.emptyRow}>
                {chats.length === 0
                  ? 'You have no open chats.'
                  : 'No chats match.'}
              </li>
            </Show>
            <For each={shownChats()}>
              {(chat, index) => (
                <>
                  <Show when={headingAt(index())}>
                    {heading => <li class={styles.workspaceRow}><ClippedText text={heading()} /></li>}
                  </Show>
                  <li class={styles.chatItem}>
                    <label class={styles.chatRow}>
                      <input
                        type="checkbox"
                        aria-label={`${chat.title}, ${chat.workerName}`}
                        checked={selected()?.agentIds.includes(chat.agentId) ?? false}
                        // Busy and not disabled during a save: a disabled control drops the focus.
                        aria-busy={isSaving(chat)}
                        disabled={!selected() || chat.closed}
                        onChange={(e) => {
                          const person = selected()
                          if (!person)
                            return
                          if (isSaving(chat))
                            e.currentTarget.checked = person.agentIds.includes(chat.agentId)
                          else
                            void setAccess(person, chat, e.currentTarget.checked)
                        }}
                      />
                      <ClippedText class={styles.chatTitle} text={chat.title} />
                      <ClippedText
                        class={styles.chatWorker}
                        text={chat.closed
                          ? 'Closed'
                          : chat.workerName}
                      />
                    </label>
                  </li>
                </>
              )}
            </For>
          </ul>
        </section>
      </div>
    </div>
  )
}

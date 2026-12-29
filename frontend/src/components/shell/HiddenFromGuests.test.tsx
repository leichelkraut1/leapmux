import { MemoryRouter, Route } from '@solidjs/router'
import { render, waitFor } from '@solidjs/testing-library'
import { createSignal } from 'solid-js'
import { describe, expect, it, vi } from 'vitest'
import { HiddenFromGuests } from './HiddenFromGuests'
import { openPreferences, PreferencesAddress, showPreferencesDialog } from './UserMenuState'

const [user, setUser] = createSignal<{ sharedOnly: boolean } | null>(null)
vi.mock('~/context/AuthContext', () => ({ useAuth: () => ({ user: () => user() }) }))

describe('HiddenFromGuests', () => {
  it('opens Preferences for a normal account and never for a guest', async () => {
    setUser({ sharedOnly: true })
    render(() => (
      <MemoryRouter root={() => <HiddenFromGuests><PreferencesAddress /></HiddenFromGuests>}>
        <Route path="*" component={() => null} />
      </MemoryRouter>
    ))
    openPreferences()
    expect(showPreferencesDialog()).toBeNull()

    setUser({ sharedOnly: false })
    openPreferences()
    await waitFor(() => expect(showPreferencesDialog()).not.toBeNull())
    setUser({ sharedOnly: true })
    expect(showPreferencesDialog()).toBeNull()
  })
})

import type { OAuthProviderInfo } from '~/generated/proto/leapmux/v1/auth_pb'
import { Route, Router } from '@solidjs/router'
import { render, screen } from '@solidjs/testing-library'
import { expect, it } from 'vitest'
import { OAuthProviderList } from './OAuthProviderList'

const google = { id: 'google', name: 'Google', providerType: 'oidc', loginUrl: '/auth/idp/google/login' } as OAuthProviderInfo

// The Hub serves the address of a provider. The router takes over every other link of this origin,
// and the app has no page there.
it('leaves a provider link to the browser', async () => {
  render(() => (
    <Router>
      <Route
        path="*"
        component={() => (
          <>
            <OAuthProviderList providers={[google]} verb="Sign In with" />
            <a href="/signup">Sign Up</a>
          </>
        )}
      />
    </Router>
  ))
  const link = await screen.findByRole('link', { name: 'Sign In with Google' })
  const takenByRouter = (element: HTMLElement) => {
    let taken = false
    const read = (event: Event) => {
      taken = event.defaultPrevented
      // The test page must not navigate.
      event.preventDefault()
    }
    window.addEventListener('click', read, { once: true })
    element.click()
    return taken
  }

  expect(takenByRouter(screen.getByRole('link', { name: 'Sign Up' }))).toBe(true)
  expect(takenByRouter(link)).toBe(false)
})

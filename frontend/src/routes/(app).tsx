import type { Component } from 'solid-js'
import { createMemo, createSignal, onMount, Show } from 'solid-js'
import { Dynamic } from 'solid-js/web'
import { AuthGuard } from '~/components/common/AuthGuard'
import { BootSplash } from '~/components/common/BootSplash'
import { showStickyWarnToast } from '~/components/common/Toast'
import { AppShell } from '~/components/shell/AppShell'
import { useAuth } from '~/context/AuthContext'
import { WorkspaceProvider } from '~/context/WorkspaceContext'
import { scheduleRenderPipelineWarmup } from '~/lib/renderPipelineWarmup'

/** The screen of a person who has only shared chats. Loaded on demand, so nobody else downloads it. */
function SharedApp() {
  const [shell, setShell] = createSignal<Component>()
  onMount(() => {
    import('~/components/shared/SharedShell').then(
      mod => setShell(() => mod.SharedShell),
      (error: unknown) => showStickyWarnToast('Cannot load the shared chats. Reload the page.', error),
    )
  })
  return (
    <Show when={shell()} fallback={<BootSplash />}>
      {Shell => <Dynamic component={Shell()} />}
    </Show>
  )
}

/**
 * Ensure idle pipeline warmup and persisted-artifact sweeping still run after
 * client-side sign-in from `/login` (where `entry-client.tsx` skipped warmup).
 */
function AuthenticatedWarmup() {
  onMount(scheduleRenderPipelineWarmup)
  return null
}

/**
 * Authenticated app shell. `/` is the group's only route: there is no
 * per-workspace path, so switching workspaces never remounts anything. Which
 * workspace is active lives in `WorkspaceProvider`'s signal, persisted per user
 * to browser storage by `createWorkspaceSwitcher`.
 *
 * This layout renders AppShell directly. The single leaf under `(app)/`
 * returns null and gives the router a match for `/`. To display another leaf's
 * content, the layout must render the router's children.
 *
 * To add such a route: give AppShell back a `children` prop and an arm that
 * renders it for non-workspace paths (`hasWorkspaceDesktopChrome` is the
 * predicate that separates them), then pass `props.children` through below. The
 * arm that used to do this wrapped children in a full-window scroll container;
 * a mobile-safe replacement must not let that container become page-scrollable
 * underneath nested mobile UI, which is why iOS needed the guard it carried.
 */
export default function AppLayout() {
  const auth = useAuth()
  // A person who has only shared chats gets a screen of their own. The Hub refuses them the rest.
  const sharedOnly = createMemo(() => auth.user()?.sharedOnly === true)
  return (
    <AuthGuard>
      <AuthenticatedWarmup />
      <Show
        when={sharedOnly()}
        fallback={(
          <WorkspaceProvider>
            <AppShell />
          </WorkspaceProvider>
        )}
      >
        <SharedApp />
      </Show>
    </AuthGuard>
  )
}

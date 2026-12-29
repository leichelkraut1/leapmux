import type { ParentComponent } from 'solid-js'
import { Show } from 'solid-js'
import { useAuth } from '~/context/AuthContext'

/** Renders its children for every account but a guest, who has only shared chats. */
export const HiddenFromGuests: ParentComponent = (props) => {
  const auth = useAuth()
  return <Show when={!auth.user()?.sharedOnly}>{props.children}</Show>
}

import type { Component } from 'solid-js'
import type { OAuthProviderInfo } from '~/generated/proto/leapmux/v1/auth_pb'

import { For, Show } from 'solid-js'
import * as styles from './LoginPage.css'

interface OAuthProviderListProps {
  providers: OAuthProviderInfo[]
  verb: string
  /** Omit it to draw no divider beneath the buttons. */
  dividerText?: string
  buildUrl?: (provider: OAuthProviderInfo) => string
}

export const OAuthProviderList: Component<OAuthProviderListProps> = (props) => {
  const url = (provider: OAuthProviderInfo) =>
    props.buildUrl
      ? props.buildUrl(provider)
      : provider.loginUrl

  return (
    <>
      <div class="vstack gap-2">
        <For each={props.providers}>
          {provider => (
            // The Hub serves this path. Without "external" the router opens it inside the app.
            <a href={url(provider)} rel="external" class={styles.oauthButton}>
              {props.verb}
              {' '}
              {provider.name}
            </a>
          )}
        </For>
      </div>
      <Show when={props.dividerText}>
        <div class={styles.divider}>
          <span>{props.dividerText}</span>
        </div>
      </Show>
    </>
  )
}

import type { ParentComponent } from 'solid-js'
import type { PermissionPrompt } from '../model/controlPrompt'
import type { ControlRequest } from '~/stores/control.store'
import { createMemo, createUniqueId, Show } from 'solid-js'
import { isObject } from '~/lib/jsonPick'
import * as styles from '../ControlRequestBanner.css'
import { MarkdownText } from '../MarkdownText'
import { CollapsibleText } from './CollapsibleText'
import { ControlJson } from './ControlJson'
import { canAnswerControlRequest, controlRequestImageScope } from './controlResponseState'

/**
 * The permission body: what the call is, why it needs approval, the text it asks the
 * reader to approve, and its arguments.
 *
 * It draws every field of the model's permission EXCEPT the options, which are the
 * answers -- those belong to the actions half, beside the buttons that send one.
 * The elicitation form draws the same body for an input request, which states no
 * options at all.
 */
export const PermissionRequestContent: ParentComponent<{
  request: ControlRequest
  source: Omit<PermissionPrompt, 'options'>
  /** The reader is a guest, whose agent works on the PC of somebody else. */
  guest?: boolean | undefined
}> = (props) => {
  const fallbackScopeId = createUniqueId()
  const markdownContext = {
    get imageScope() {
      return controlRequestImageScope(props.request, fallbackScopeId)
    },
  }
  /** What a command does, in one sentence of the agent. The banner draws it as text. */
  const description = createMemo(() => {
    const { input, command } = props.source
    return command !== undefined && isObject(input) && typeof input.description === 'string' && input.description.trim() !== ''
      ? input.description
      : undefined
  })
  const details = createMemo(() => {
    const { input, command } = props.source
    if (command === undefined || !isObject(input))
      return input
    return Object.fromEntries(Object.entries(input).filter(([key, value]) =>
      !(key === 'command' && value === command) && !(key === 'description' && value === description())))
  })
  return (
    <>
      <div class={styles.controlBannerTitle}>
        {canAnswerControlRequest(props.request)
          ? props.guest
            ? 'Allow this on the owner\'s PC?'
            : 'Permission required'
          : 'Permission request'}
      </div>
      <Show when={description() !== props.source.reason && description()}>
        <div class={styles.bannerReason}>{description()}</div>
      </Show>
      <Show when={props.source.title}>
        <div class={styles.bannerHint}>{props.source.title}</div>
      </Show>
      <Show when={props.source.reason}>
        <div class={styles.bannerReason}>{props.source.reason}</div>
      </Show>
      <Show when={props.source.text}>
        {text => <MarkdownText text={text()} context={markdownContext} />}
      </Show>
      {props.children}
      <Show when={props.source.command !== undefined}>
        <CollapsibleText text={props.source.command!} maxLines={6} class={styles.bannerCodeBlock} />
      </Show>
      <ControlJson value={details()} hideEmpty />
      <Show when={props.source.workingDirectory}>
        <div class={styles.bannerHint}>
          Directory:
          {' '}
          {props.source.workingDirectory}
        </div>
      </Show>
    </>
  )
}

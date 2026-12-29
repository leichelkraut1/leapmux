/**
 * The session of a guest ended, and not through Log Out. The sign-in page says so once.
 *
 * In memory alone, because the app moves to that page without a load.
 */
let ended = false

export function markSharedAccessEnded(): void {
  ended = true
}

/** Read the mark, and clear it. */
export function takeSharedAccessEnded(): boolean {
  const value = ended
  ended = false
  return value
}

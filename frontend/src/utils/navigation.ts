/**
 * Hard browser navigation (a full page load to `url`), wrapped in a function so
 * it can be mocked in tests — jsdom's `window.location` is read-only and cannot
 * be spied on directly. Use this for leaving the SPA entirely (e.g. handing the
 * browser to an OAuth client's callback); use react-router for in-app navigation.
 *
 * A URL that differs from the current one at most in its fragment would only
 * scroll, not load, so it is reloaded explicitly: after signing in on
 * `/memories/x#heading` the app has to start again with the new session.
 */
export function hardRedirect(url: string): void {
  const reload = staysInDocument(url, window.location.href)
  window.location.assign(url)
  if (reload) window.location.reload()
}

/** Whether the browser treats going from `current` to `url` as a mere scroll. */
export function staysInDocument(url: string, current: string): boolean {
  const target = new URL(url, current)
  const [page] = current.split('#')
  return target.hash !== '' && target.href.split('#')[0] === page
}

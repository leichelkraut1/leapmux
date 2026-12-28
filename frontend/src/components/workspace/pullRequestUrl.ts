/** `git@host:owner/repo.git`, the short form of an SSH remote. */
const SCP_REMOTE_RE = /^(?:[^@/]+@)?([^:/@]+):(?!\/\/)(.+)$/
/** Hosts whose page for a new pull request has another address. */
const OTHER_HOST_RE = /gitlab|bitbucket/i

/**
 * The web page that opens a new pull request for `branch`, or undefined when
 * the origin URL does not name a repository on GitHub, Gitea or a compatible host.
 *
 * GitHub and Gitea both serve `/<owner>/<repo>/compare/<branch>`, which
 * compares the branch with the default branch. `expand=1` opens the form on
 * GitHub, and Gitea ignores it. So a self-hosted name needs no guess about
 * which of the two it runs.
 *
 * The result is composed from the host and the path alone, because an origin
 * URL can hold a user name and a token.
 */
export function newPullRequestUrl(originUrl: string, branch: string): string | undefined {
  const scp = originUrl.match(SCP_REMOTE_RE)
  let remote: URL
  try {
    remote = new URL(scp
      ? `ssh://${scp[1]}/${scp[2]}`
      : originUrl)
  }
  catch {
    return undefined
  }

  let site: string
  if (remote.protocol === 'https:' || remote.protocol === 'http:') {
    site = `${remote.protocol}//${remote.host}`
  }
  else if (remote.protocol === 'ssh:' && remote.hostname.includes('.')) {
    // The port of the SSH server says nothing about the web server. A name
    // without a dot can be an alias from the SSH configuration of the Worker.
    site = `https://${remote.hostname === 'ssh.github.com' ? 'github.com' : remote.hostname}`
  }
  else {
    return undefined
  }

  const path = remote.pathname.split('/').filter(Boolean)
  if (OTHER_HOST_RE.test(remote.hostname) || path.length !== 2 || !branch)
    return undefined
  const repo = path.join('/').replace(/\.git$/, '')
  const head = branch.split('/').map(encodeURIComponent).join('/')
  return `${site}/${repo}/compare/${head}?expand=1`
}

/** Why the menu cannot open the page, or undefined when it can. */
export function pullRequestBlockedReason(originUrl: string, branch: string | undefined): string | undefined {
  if (!branch)
    return 'A pull request needs a branch. Check out a branch first.'
  if (!originUrl)
    return 'This repository has no remote named origin.'
  if (!newPullRequestUrl(originUrl, branch))
    return 'LeapMux can open this page for GitHub and Gitea only, and it does not recognize the address of origin.'
  return undefined
}

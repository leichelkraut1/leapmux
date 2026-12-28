import { describe, expect, it } from 'vitest'
import { newPullRequestUrl, pullRequestBlockedReason } from './pullRequestUrl'

describe('newPullRequestUrl', () => {
  it.each([
    ['https://github.com/o/r.git', 'https://github.com/o/r/compare/fix?expand=1'],
    ['https://github.com/o/r/', 'https://github.com/o/r/compare/fix?expand=1'],
    ['git@github.com:o/r.git', 'https://github.com/o/r/compare/fix?expand=1'],
    ['ssh://git@ssh.github.com:443/o/r.git', 'https://github.com/o/r/compare/fix?expand=1'],
    ['ssh://git@gitea.example.com:2222/o/r.git', 'https://gitea.example.com/o/r/compare/fix?expand=1'],
    ['gitea.example.com:o/r', 'https://gitea.example.com/o/r/compare/fix?expand=1'],
    ['http://gitserver:3000/o/r.git', 'http://gitserver:3000/o/r/compare/fix?expand=1'],
  ])('maps %s to its page', (origin, page) => {
    expect(newPullRequestUrl(origin, 'fix')).toBe(page)
  })

  it('drops the credentials, the query and the fragment of the remote', () => {
    expect(newPullRequestUrl('https://me:ghp_secret@github.com/o/r.git?token=t#f', 'fix'))
      .toBe('https://github.com/o/r/compare/fix?expand=1')
    expect(newPullRequestUrl('https://ghp_secret@github.com/o/r.git', 'fix')).not.toContain('secret')
  })

  it('escapes the branch and keeps its slashes', () => {
    expect(newPullRequestUrl('https://github.com/o/r', 'feature/a#1&b%'))
      .toBe('https://github.com/o/r/compare/feature/a%231%26b%25?expand=1')
  })

  it.each([
    '',
    '/srv/git/r.git',
    'C:/git/r.git',
    'C:\\git\\r.git',
    'file:///srv/r.git',
    'git@work-alias:o/r.git',
    'https://gitlab.com/o/r.git',
    'git@gitlab.example.com:o/r.git',
    'https://bitbucket.org/o/r.git',
    'https://dev.azure.com/org/project/_git/r',
    'https://github.com/r',
  ])('does not recognize %j', (origin) => {
    expect(newPullRequestUrl(origin, 'fix')).toBeUndefined()
  })
})

describe('pullRequestBlockedReason', () => {
  it('states the first obstacle, or none', () => {
    expect(pullRequestBlockedReason('https://github.com/o/r', undefined)).toContain('needs a branch')
    expect(pullRequestBlockedReason('', 'fix')).toContain('no remote named origin')
    expect(pullRequestBlockedReason('https://gitlab.com/o/r', 'fix')).toContain('does not recognize')
    expect(pullRequestBlockedReason('https://github.com/o/r', 'fix')).toBeUndefined()
  })
})

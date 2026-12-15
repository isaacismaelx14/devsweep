# Security

## Reporting a vulnerability

Please report security issues privately, not as a public issue.

Use GitHub's private vulnerability reporting: open the repository's **Security**
tab and choose **Report a vulnerability**. That opens a private advisory
visible only to you and the maintainers.

A useful report says what the problem is, what it lets someone do, and how to
reproduce it: the directory layout, the git state, the plan file or the
command that triggers it. Include your macOS version, the commit you built
from, and whether you used the app or the CLI. A reproduction that builds the
layout in a temp directory is the most useful thing you can send.

Expect an acknowledgement within a week. This is a spare-time project, so there
is no formal response window beyond that, and there is no bounty.

## What is in scope

Devsweep runs on one machine, for the person sitting at it, and its job is to
delete things. The boundary that matters is therefore not authentication but
whether it can be made to delete, or run, something it should not. Anything
that could make it remove data it should not is in scope.

In scope:

- A `safe` verdict, or a removal, for something the safety rules in
  [docs/cli.md](docs/cli.md#safety-rules) say must be kept: a dirty, locked,
  in-use or recently used worktree, a main repository, an active or pinned
  Node version, a whole pnpm store.
- Any way to make `apply` act outside where a candidate's kind belongs: outside
  the plan's roots, on `/`, the home directory or a scan root, through a
  symlink, or on a path that is not the one that was verified.
- A crafted or tampered plan file that gets `apply` to remove something the
  guards and the fresh re-classification should have refused.
- Races between the re-check and the removal that a local, unprivileged
  process could use to redirect a removal.
- Command or argument injection into the `git`, `lsof`, `pnpm`, `corepack`,
  `npm`, `uv`, `brew` or `nvm` invocations, for example through a path, a
  version string or a file devsweep reads.
- The app sending `apply --yes` for anything the person did not confirm, or for
  an item that did not pass the dry run.
- Any network traffic from devsweep other than the update checks listed under
  Privacy in the [README](README.md#privacy), or an update that installs
  a file whose sha256 does not match `checksums.txt`, or an app update that
  fails Sparkle's signature check. The sha256 check only guards against corrupt
  or truncated downloads: `checksums.txt` comes from the same GitHub release, so
  it is not protection against a compromised release, and the CLI tarballs are
  not signed.

Out of scope:

- Bugs in `git`, `pnpm`, `npm`, `uv`, Homebrew or `nvm` themselves. Report those
  upstream. If devsweep calls one of them in a way that makes an upstream issue
  exploitable when it otherwise would not be, that part is in scope here.
- What a tool's own clean command removes once devsweep has correctly decided
  to run it, when that behaviour is documented in
  [docs/cli.md](docs/cli.md), such as `brew cleanup` pruning old formula
  versions or pnpm 10 emptying a store of APFS clones.
- An attacker who already has code execution as your user, or write access to
  the files devsweep reads.
- Reports consisting only of a scanner's output, with no demonstrated impact.

## Supported versions

`main`. There are no releases yet and no backports.

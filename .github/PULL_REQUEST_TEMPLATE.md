## What this changes

<!-- One concern per pull request. What changed, and why. -->

## Why

<!-- The problem it solves, or a link to the issue it closes. -->

## Safety

<!--
Does this change what devsweep can remove, or how? If so, name the safety rule
it touches and the test that proves the new behaviour, including the cases that
must still be refused. Write "No change to what is removed" otherwise.
-->

## How it was checked

<!-- What you actually ran or clicked. For app changes, say whether you used demo mode or the real engine. -->

## Checklist

- [ ] `go vet ./...` and `gofmt -l .` (prints nothing)
- [ ] `go test ./...` and `go test -race ./...`
- [ ] `(cd app/macos/DevsweepKit && swift test)`
- [ ] `app/macos/build.sh` builds (if the app target changed)
- [ ] Tests were written first, and none runs `apply --yes` against real data
- [ ] `contract/fixtures` updated in the same change if `scan --json` or `apply --json` output changed
- [ ] `docs/cli.md` and the READMEs still describe what the code actually does
- [ ] Conventional Commits in the subject lines, branch named `<type>/<short-kebab-description>`

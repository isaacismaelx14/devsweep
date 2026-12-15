# Releasing

Releases are automatic. You write Conventional Commits, release-please keeps a
release pull request up to date, and merging that pull request publishes the CLI
and the app under one version. This page is for maintainers.

## How a release happens

```
commits on main ──> release-please ──> release PR (version bump + CHANGELOG.md)
                                              │ you merge it
                                              ▼
                       tag vX.Y.Z + DRAFT GitHub release (changelog as notes)
                                              │ same workflow run
                                              ▼
        build job (macOS 26): test, check the Sparkle key, build, sign, notarize
        if possible, package, sign the update feed, add install notes, upload
        assets, and only then publish the release (leave draft)
                                              │
                                              ▼
        homebrew job: if this is the latest release, render the formula and cask
        and push them to the tap
```

Everything lives in [`.github/workflows/release.yml`](../.github/workflows/release.yml).
The build runs in the same workflow because a tag created with `GITHUB_TOKEN`
does not start other workflows. release-please creates the release as a draft
(`draft` and `force-tag-creation` in `release-please-config.json`; the second
makes it create the git tag right away, which release-please needs to find the
previous release). The build job publishes it as its last step, so
`releases/latest`, which the app's feed and `install.sh` follow, never points
at a release without its files. If a build fails, the draft stays a draft and
nothing changes for users; fix the cause and rebuild (below).

### Cutting a release

1. Merge your changes to `main` with Conventional Commit messages. See the table
   in [CONTRIBUTING.md](../CONTRIBUTING.md#commit-types-decide-versions).
2. Open the pull request titled **chore(main): release X.Y.Z** that
   release-please maintains. Read the proposed version and the changelog. To
   change the notes, fix the commit messages or edit the pull request's
   changelog text; to force a version, push an empty commit with a
   `Release-As: 0.7.0` footer.
3. Merge it. That is the release. Watch **Actions > Release**. The first run
   after setup takes the longest, because Sparkle is fetched and nothing is
   cached.
4. Check the release page: the DMG, the zip, two tarballs, `checksums.txt`,
   `appcast.xml`, and the install section under the changelog.

Nothing else is needed. In particular do not create tags by hand, and do not
publish the draft by hand: the build does it after the assets are uploaded.

### Rebuilding a release

If a signing secret was wrong or a step failed after the release was created,
fix the cause and run **Actions > Release > Run workflow** with the existing tag,
for example `v0.6.0`. It rebuilds from that tag, replaces the assets
(`--clobber`) and replaces the install section of the notes, then publishes the
release if it was still a draft. It marks the release as "latest" only if it is
the highest published version, so rebuilding an old tag never moves "latest"
backwards, and the tap step runs only when the tag is the latest release. The
build number is the commit count at the tag, so a rebuild keeps the same one.

### What is published

| Asset | For |
|---|---|
| `Devsweep-<ver>.dmg` | People installing the app; the Homebrew cask |
| `Devsweep-<ver>.zip` | The Sparkle updater, which is described by `appcast.xml` |
| `appcast.xml` | The feed the app reads at `releases/latest/download/appcast.xml`. It names only the latest build. |
| `devsweep_<ver>_darwin_arm64.tar.gz`, `..._darwin_amd64.tar.gz` | The CLI: Homebrew formula, `install.sh`, `devsweep update` |
| `checksums.txt` | sha256 of the DMG, zip and tarballs. `install.sh`, `devsweep update` and the Homebrew files use it. It is an integrity check against corrupt or truncated downloads, served from the same release over HTTPS. It is not a signature: the tarballs are not signed, and only the app's updates are (Sparkle EdDSA). |

As a second line of defence, `devsweep update` and the CLI's update notice
ignore a release until its tarball for the Mac and `checksums.txt` are both
attached.

## Versions

- One version for the CLI and the app, tags `vX.Y.Z`.
- Below 1.0, `feat:` is a minor bump and `fix:` a patch, and a breaking change
  is a minor bump too (`bump-minor-pre-major`), so nothing jumps to 1.0 by
  accident. To release 1.0.0, push a commit with a `Release-As: 1.0.0` footer.
- The pipeline starts from `.release-please-manifest.json`, which says `0.5.0`,
  so the first `feat:` produces 0.6.0. `bootstrap-sha` in
  `release-please-config.json` is the commit the pipeline was set up on, so the
  first changelog covers only what came after it. The older history is kept by
  hand at the bottom of [CHANGELOG.md](../CHANGELOG.md).
- The CLI gets its version from `-ldflags -X` (default `dev`). The app gets
  `CFBundleShortVersionString` from the tag and `CFBundleVersion` from the number
  of commits, which only grows. Sparkle decides what is newer from that number.

## Secrets and settings

Set them under **Settings > Secrets and variables > Actions**, or with
`gh secret set NAME`.

| Name | Required | What it is for |
|---|---|---|
| `SPARKLE_PRIVATE_KEY` | **Yes** | The EdDSA private key that signs `appcast.xml`. Installed apps accept an update only if the feed is signed with the key that matches their `SUPublicEDKey`. Before building, the workflow signs a scratch file with it and checks the signature against `app/macos/sparkle-public-ed-key` (`scripts/check-sparkle-key.sh`), so a wrong secret fails early with a clear message and the key is never printed. The build fails without it. **Back it up. If you lose it, apps already installed can never update.** |
| `HOMEBREW_TAP_TOKEN` | No | A token that can push to `isaacismaelx14/homebrew-tap` (a fine-grained personal access token with **Contents: read and write** on that repo only). Without it the tap step is skipped with a notice and everything else still works. |
| `CODESIGN_P12` | **One of this or `DEVELOPER_ID_P12`** | An Apple Development certificate and its private key, exported as a `.p12` and base64 encoded. Keeps the app's signature the same from release to release, so the Full Disk Access grant survives updates. |
| `CODESIGN_P12_PASSWORD` | With `CODESIGN_P12` | The password you set when exporting the `.p12`. |
| `DEVELOPER_ID_P12` | **One of this or `CODESIGN_P12`** | A "Developer ID Application" certificate as a base64 `.p12`. Takes precedence over `CODESIGN_P12`. |
| `DEVELOPER_ID_P12_PASSWORD` | With `DEVELOPER_ID_P12` | Its export password. |
| `NOTARY_APPLE_ID`, `NOTARY_PASSWORD`, `NOTARY_TEAM_ID` | With `DEVELOPER_ID_P12`, to notarize | Your Apple ID, an app-specific password for it, and your team ID. With all three, the app and the DMG are notarized and stapled. |
| `RELEASE_PLEASE_TOKEN` | No | A personal access token (Contents and Pull requests: read and write). Without it release-please uses `GITHUB_TOKEN`, and workflows such as CI do not run on the release pull request it opens. With it they do. |

Each secret is handed only to the workflow step that uses it. The signing tier
is chosen from booleans (`secrets.X != ''`), so that step never sees a secret,
and `scripts/notarize.sh` saves the Apple credentials as a notarytool keychain
profile in the temporary CI keychain (the password goes through stdin) rather
than passing the password on a command line.

Also in the repository settings: **Settings > Actions > General > Workflow
permissions > Allow GitHub Actions to create and approve pull requests** must be
on, or release-please cannot open the release pull request.

### Signing tiers

The build picks the first tier that applies and says which one in the release
notes. **There is no ad-hoc tier for published releases: with no certificate
secret the release job fails.** Ad-hoc signing (and the
`disable-library-validation` entitlement it needs to load Sparkle) exists only
for local builds with `build.sh`. A step after the build also checks that the
signed app has a team identifier, the hardened runtime and no
`disable-library-validation`, and `DEVSWEEP_RELEASE=1` makes `build.sh` itself
refuse a team-less identity.

| Tier | When | What users see |
|---|---|---|
| Notarized | `DEVELOPER_ID_P12` and all three `NOTARY_*` secrets | The app opens with no warning. |
| Signed | `DEVELOPER_ID_P12` without notary secrets, or `CODESIGN_P12` | Stable signature, so Full Disk Access survives updates. First open needs **Open Anyway**; the notes explain it. |

Homebrew casks get the "downloaded from the internet" mark, so with a tier other
than notarized the cask install also needs **Open Anyway**. Homebrew's own
cask repository is moving away from casks that do not pass Gatekeeper; a third
party tap is not affected, but notarization is the smoothest route.

## One-time setup

1. **The tap.** Create the repository `isaacismaelx14/homebrew-tap` (public,
   with a default branch, even if it only has a README). The workflow writes
   `Formula/devsweep.rb` and `Casks/devsweep-app.rb` into it. Then create the
   `HOMEBREW_TAP_TOKEN` secret.
2. **The Sparkle key pair.** Build once so SwiftPM fetches Sparkle, then:

   ```sh
   app/macos/build.sh    # warns about the placeholder, which is fine
   BIN=app/macos/Devsweep/.build/artifacts/sparkle/Sparkle/bin
   $BIN/generate_keys                          # stores the private key in your login keychain
                                               # and prints the public key
   $BIN/generate_keys -x sparkle-private.key   # exports the private key to a file
   gh secret set SPARKLE_PRIVATE_KEY < sparkle-private.key
   ```

   Put the **public** key into [`app/macos/sparkle-public-ed-key`](../app/macos/sparkle-public-ed-key),
   replacing the placeholder line, and commit it (`build:` or `feat:` as fits).
   Keep the exported private key file in a password manager and delete it from
   disk. Never commit it. Release builds refuse to run while the placeholder is
   still there.
3. **Signing certificate (recommended).** In Keychain Access, export your
   "Apple Development" certificate with its private key as a `.p12`, then:

   ```sh
   base64 -i devsweep-signing.p12 | gh secret set CODESIGN_P12
   gh secret set CODESIGN_P12_PASSWORD
   ```

   These certificates expire after a year; export the renewed one before then.
4. **Notarization (optional).** With a paid Apple Developer account, create a
   "Developer ID Application" certificate, export it the same way as
   `DEVELOPER_ID_P12` and `DEVELOPER_ID_P12_PASSWORD`, make an app-specific
   password at account.apple.com, and set `NOTARY_APPLE_ID`, `NOTARY_PASSWORD`
   and `NOTARY_TEAM_ID`.
5. **Repository settings.** Allow Actions to create pull requests (above), and
   optionally add `RELEASE_PLEASE_TOKEN`.

## Trying the packaging locally

The scripts never upload anything. This builds everything a release would
publish into a scratch directory:

```sh
DEVSWEEP_VERSION=0.6.0 DEVSWEEP_BUILD=42 app/macos/build.sh   # or DEVSWEEP_SIGN_IDENTITY=- for ad hoc
VERSION=0.6.0 DIST=/tmp/devsweep-release scripts/package-release.sh all
scripts/render-homebrew.sh 0.6.0 /tmp/devsweep-release/checksums.txt /tmp/devsweep-tap
ruby -c /tmp/devsweep-tap/Formula/devsweep.rb /tmp/devsweep-tap/Casks/devsweep-app.rb
scripts/release-notes.sh 0.6.0 signed
```

To test `install.sh` against those files, point it at a directory laid out like
a release:

```sh
mkdir -p /tmp/site/download/v0.6.0 && cp /tmp/devsweep-release/* /tmp/site/download/v0.6.0/
DEVSWEEP_BASE_URL=file:///tmp/site install.sh --version 0.6.0 --bin-dir /tmp/bin
```

The appcast needs the real private key and is only generated in CI.

## The scripts

| Script | Does |
|---|---|
| `app/macos/build.sh` | Builds and signs `Devsweep.app` (see [its README](../app/macos/README.md)) |
| `scripts/package-release.sh` | CLI tarballs, zip, DMG and `checksums.txt` |
| `scripts/check-sparkle-key.sh` | Checks the private key secret against the committed public key |
| `scripts/notarize.sh` | Submits to Apple, checks the verdict, staples |
| `scripts/release-notes.sh` | The install section of the release notes |
| `scripts/render-homebrew.sh` | Fills in `packaging/homebrew/*.rb.in` from `checksums.txt` |
| `install.sh` | What users run; not used by the workflow |

# Contributing

`main` holds the source of each plugin.

## Check a change

Use Node 26 and pnpm 12.8.1, the versions used by Peppy. Unlike `openchamber-plugins`, this repository uses pnpm rather than Bun.

```sh
pnpm install
pnpm run check
pnpm test
pnpm run build whatsapp
pnpm run package whatsapp
pnpm run validate
```

Pass the plugin id without `--`: pnpm 12 forwards a literal `--` to the script, which the tooling ignores. Usage messages show the same form.

Packaging needs a prepared `plugins/whatsapp/desktop/` tree. The packager runs on Node alone and uses no external archive tool. A combined package (with `--server`) accepts only printable ASCII entry names, so its case-collision check matches the bridge's. Without `--server`, it writes a desktop-only `artifacts/whatsapp/whatsapp.zip` with `peppy-plugin.json` at the ZIP root. It also writes `whatsapp.zip.sha256` and `SHA256SUMS`. A release package always includes the server tree (see [Build the WhatsApp package](#build-the-whatsapp-package)). Validation skips a plugin whose source has not yet landed.

The validator checks the manifest against the plugin contract (id, name, semver, `apiVersion` 1, permissions, https-only origins without IP literals, icon and main, and contribution ids and counts), the asset types by magic bytes, the file, size and path limits, and the packed size when a ZIP exists.

## Build the WhatsApp package

The WhatsApp package is one ZIP. Desktop files sit at the root. The server part sits under `server/`: the connector program, its licence files, `SOURCE` and `THIRD_PARTY_NOTICES.md`. The packager writes `server/peppy-network.json` with the program's SHA-256.

Prerequisites: Docker with buildx and a Peppy checkout.

1. Build the server tree for one architecture. Releases ship `linux/amd64`. Build `linux/arm64` only for local verification.

   ```sh
   docker buildx build \
     --build-context peppy=/path/to/peppy \
     --platform linux/amd64 \
     -f plugins/whatsapp/connector/Dockerfile \
     --output type=local,dest=artifacts/whatsapp-server \
     .
   ```

   This writes `artifacts/whatsapp-server/server/`. The build fails if the program cannot load its shared libraries on the runtime base.

   Local builds attach no source archive. Either keep this repository checkout and the Peppy checkout at the revisions you build, or add `--build-arg COMPANION_REVISION=<commit> --build-arg PEPPY_REVISION=<commit>` to the command so that `server/SOURCE` names them. Without both arguments, `server/SOURCE` keeps placeholder revisions.

2. Package the desktop files and the server tree:

   ```sh
   pnpm run package whatsapp -- --server artifacts/whatsapp-server
   ```

   This writes `artifacts/whatsapp/whatsapp.zip`, `whatsapp.zip.sha256` and `SHA256SUMS`. The ZIP is deterministic: identical inputs give an identical ZIP.

### Check the package

From the repository root, run the normal checks and the packager's validator:

```sh
pnpm run check
pnpm test
pnpm run validate
```

Then run the Go `packagecheck` test against the built ZIP. Give it an absolute path:

```sh
PEPPY_SRC=/path/to/peppy tooling/go-work.sh
cd plugins/whatsapp/connector
PEPPY_PLUGIN_PACKAGE=/absolute/path/to/artifacts/whatsapp/whatsapp.zip go test -count=1 ./packagecheck/
```

## Releases

### Release the WhatsApp package

Prerequisites:

- `COSIGN_PRIVATE_KEY` and `COSIGN_PASSWORD` are environment secrets of `release`. The environment permits only `main` and requires the owner's approval before a job can use them. The "Release tags" ruleset stops any `*-v*` tag from being moved or deleted once it exists. Release assets are not locked; the published `.sig` and `.sha256` are what users verify. The workflow's `if: github.ref` check is not a security control by itself: another branch can change the workflow. The release publishes no image, so it needs no registry credentials.
- The public key `cosign.pub` at the repository root is the pair for `COSIGN_PRIVATE_KEY`. Operators pin this file as `publisherKey`. A new key pair stops automatic updates for existing installs until operators copy the new public key.
- The Peppy commit named by `peppy_ref` contains the plugin host and the SDK that the package uses and is an ancestor of Peppy's protected `production` branch.
- That Peppy commit must also include `crates/plugin-package/tests/external_package.rs`; the release runs this desktop-reader test against the actual package and fails if the test is missing.

Dispatch the release workflow (`.github/workflows/release.yml`) from `main` with:

- `version`: the `x.y.z` version in `plugins/whatsapp/desktop/peppy-plugin.json`. The server manifest uses the same version.
- `peppy_ref`: the 40-character Peppy commit SHA that the package is built against.
- `min_peppy_version`: the lowest Peppy version that can run this package. This value is informational: Peppy does not read it as a compatibility gate.

The workflow:

1. builds the program, its licence files, the source archive and the server tree, then packages them;
2. signs `whatsapp.zip` with `cosign sign-blob`, using the release key;
3. verifies the signature with `cosign verify-blob` and with the Go verifier that Peppy's bridge uses;
4. creates the tag `whatsapp-vX.Y.Z` at the dispatched commit and publishes the release with `whatsapp.zip`, `whatsapp.zip.sha256`, `whatsapp.zip.sig` and the source archive.

Do not claim a release exists until its package, checksum, signature and source are all attached.

Before publishing, the workflow creates `whatsapp-connector-source.tar.gz` from the companion commit, the Peppy bridge module, patched whatsmeow and workspace-vendored Go modules. It verifies an offline build of the program, then attaches the archive and its SHA-256 to the release notes. The full three-year written offer of source for any GPL or LGPL component is in `server/SOURCE`, inside the package. The release notes carry a short version of that offer and point to the file.

To check a downloaded release:

```sh
shasum -a 256 -c whatsapp.zip.sha256
cosign verify-blob --key cosign.pub --signature whatsapp.zip.sig --insecure-ignore-tlog=true whatsapp.zip
```

Release 0.1.0 is the last image release. Its image, `hub.docker.visnovsky.us/library/peppy-connector-whatsapp`, stays published for existing installs. Later releases publish no image.

### Recovery

- If no tag exists, fix the cause and re-run the failed jobs, or all jobs, in the **original Actions run**. An existing tag is always refused by the workflow.
- If a tag exists, inspect its exact commit and compare it with the original run's dispatched commit. Inspect GitHub's release state, including drafts; a lost response may mean the release was already published. Stop if the commit or release does not match, or if the state is unclear.
- For a matching draft, retrieve the original run's verified package and signature artifacts, verify their checksums and signature, and compare any existing draft assets. Complete that draft with those original verified assets, or remove only that matching draft. Do not substitute assets from another run.
- For an unpublished orphan tag, first confirm the exact commit and that no published release exists. The "Release tags" ruleset blocks the removal, so the owner must disable it for that one removal and re-enable it at once; then rerun the original run. Otherwise escalate for manual recovery.
- Never move or delete a published `whatsapp-v*` tag. Publish a new version instead.

## Workflows

`.github/workflows/ci.yml` runs the repository checks. Its Go job checks out Peppy at `production` by default. Until the Peppy PR merges, dispatch the workflow with `peppy_ref` set to the Peppy branch. The Go job generates a `go.work` against that checkout.

## Add a plugin

Create `plugins/<id>/` with a user-facing README, license, third-party notices and source. Register its desktop package in `tooling/plugins.js`, add it to the root README and test its package before release. Packages contain `peppy-plugin.json` and `main.js` at their root.

Every plugin folder includes its own `LICENSE` and `TERMS.md`. `TERMS.md` is that plugin's independent terms of use, separate from Peppy's Terms of Use. Use this outline:

1. **Title:** "Terms of use for the Peppy <name> plugin and connector" (or plugin only).
2. **What it is:** each component, its licence, what it reads or sends, and its network origins from `peppy-plugin.json`.
3. **Licenses:** links to each `LICENSE` and to the third-party notices; the licences govern rights to the software, the terms do not limit them, and the software comes with no warranty.
4. **Separate from Peppy:** not covered by Peppy's Terms of Use or Peppy Hosted.
5. **Third-party services:** the external service's terms, its trademark notice and any unofficial client library.
6. **Your data:** where data is stored or processed.
7. **Changes and contact:** where changes appear and where to report issues.

Link `TERMS.md` from the plugin's README and the root README.

## Plugin notes

### WhatsApp

- `plugins/whatsapp/desktop/` contains the Apache-2.0 desktop plugin.
- `plugins/whatsapp/connector/` is the GPL-3.0-or-later Go module. Its Dockerfile builds the program and its licence files into the package's `server/` tree against a Peppy checkout. An `ldd` check in that build fails when the program cannot load its shared libraries on the runtime base.
- Run `PEPPY_SRC=/path/to/peppy tooling/go-work.sh` before building or testing the connector; it prepares the pinned whatsmeow source. Update `whatsmeow-send-safety.patch` and its SHA-256 together, and never re-enable message-frame retransmission.
- `plugins/whatsapp/connector/license-inventory.json` inventories Go module licences; `plugins/whatsapp/THIRD_PARTY_NOTICES.md` carries linked-module notices. Run `tooling/check-go-licenses.sh` after dependency changes. The Peppy bridge must not import WhatsApp dependencies.
- To refresh the vendored SDK, from the Peppy checkout run `pnpm --filter @peppy/plugin-sdk pack --pack-destination <scratch-directory>`. Copy the resulting tarball to `vendor/`, update the file dependency in `package.json` if its version changed, then run `pnpm install` here to refresh the lockfile.

## Screenshots

User-facing screenshots belong in `.github/screenshots/`. Use fictional data and never capture a real sign-in QR code.

## Agent guidance

Repository rules are in [`.agents/repository.md`](.agents/repository.md).

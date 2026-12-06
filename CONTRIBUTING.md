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

Packaging needs `zip` and a prepared `plugins/whatsapp/desktop/` tree. It writes `artifacts/whatsapp/whatsapp.zip`, with `peppy-plugin.json` at the ZIP root, and `SHA256SUMS`. Validation skips a plugin whose source has not yet landed.

The validator checks the manifest against the plugin contract (id, name, semver, `apiVersion` 1, permissions, https-only origins without IP literals, icon and main, and contribution ids and counts), the asset types by magic bytes, the file, size and path limits, and the packed size when a ZIP exists.

## Releases

### Publish the connector for WhatsApp

Prerequisites:

- The `release` environment has `HARBOR_USERNAME`, `HARBOR_PASSWORD`, `COSIGN_PRIVATE_KEY` and `COSIGN_PASSWORD` secrets.
- The companion signing public key is committed as `cosign.pub`.
- Harbor enforces tag immutability for `peppy-connector-whatsapp` `sha-*` and version tags.
- Harbor's `library` project must allow unsigned manifest reads: both `enable_content_trust` and `enable_content_trust_cosign` must be `"false"`. The workflow checks the API before publishing because it validates the pushed digest before signing it. If the API doesn't return HTTP 200 to the runner (for example, the outside proxy returns 401), set the `release` environment variable `HARBOR_UNSIGNED_READS_CONFIRMED` to `true` only after confirming both flags are `"false"` from a network that can reach Harbor's API. An accessible API reporting otherwise always blocks publishing. If the policy changes, the post-push read-back still fails safe, so nothing unsigned is promoted.
- The workflow reads remote images with BuildKit instead of daemon pulls, because the outside proxy rejects the daemon's token POST with HTTP 403.
- Peppy's signed connector base image has been published and its digest and production commit are known. Set the repository variable `PEPPY_COSIGN_PUBLIC_KEY` to verify its signature in the workflow.

Dispatch **Release connector for WhatsApp** from `main` with:

- `version`: the `x.y.z` version in `plugins/whatsapp/desktop/peppy-plugin.json`.
- `peppy_connector_image`: `hub.docker.visnovsky.us/library/peppy-connector@sha256:<digest>`.
- `peppy_ref`: the 40-character Peppy production commit SHA matching the base image.

The workflow packages the plugin, signs and publishes the image, and creates the release at the dispatched companion commit. Do not claim a release exists until its package, checksum and source are available.

Before publishing, it creates `whatsapp-connector-source.tar.gz` from the companion commit, the Peppy bridge module, patched whatsmeow and workspace-vendored Go modules. It verifies an offline bridge build, then attaches the archive and its SHA-256 in the release notes. The image's `SOURCE` and release notes also offer source of any GPL or LGPL image component on request to support@peppy.pro for three years from release.

### Recovery

- If the image was pushed and signed but no release was created, fix the cause and re-run failed jobs or all jobs in the **original Actions run**. The workflow verifies and reuses the immutable image. A fresh dispatch after `main` advances uses a different companion SHA and cannot reuse an existing version tag.
- If a connection loss or failure leaves an unsigned `sha-…` tag, the workflow refuses to reuse it. Harbor immutability also blocks deletion: after fixing the cause, dispatch from a new companion commit to obtain a different immutable tag. Do not overwrite the old tag.
- If a draft release is orphaned, verify that it is a draft for the intended tag and that no published release exists for that tag. Delete only that draft, then re-run failed jobs or all jobs in the original Actions run.

## Workflows

`.github/workflows/ci.yml` runs the repository checks. The `go` and `image` jobs check out Peppy at `production` by default. Until the Peppy PR merges, dispatch the workflow with `peppy_ref` set to the Peppy branch. The Go job generates a `go.work` against that checkout.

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
- `plugins/whatsapp/connector/` is the GPL-3.0-or-later Go module. Its Dockerfile builds the bridge against a Peppy checkout and layers it on Peppy's connector image. The image build runs an `ldd` guard to catch unresolved runtime libraries.
- Run `PEPPY_SRC=/path/to/peppy tooling/go-work.sh` before building or testing the connector; it prepares the pinned whatsmeow source. Update `whatsmeow-send-safety.patch` and its SHA-256 together, and never re-enable message-frame retransmission.
- `plugins/whatsapp/connector/license-inventory.json` inventories Go module licences; `plugins/whatsapp/THIRD_PARTY_NOTICES.md` carries linked-module notices. Run `tooling/check-go-licenses.sh` after dependency changes. The Peppy bridge must not import WhatsApp dependencies.
- To refresh the vendored SDK, from the Peppy checkout run `pnpm --filter @peppy/plugin-sdk pack --pack-destination <scratch-directory>`. Copy the resulting tarball to `vendor/`, update the file dependency in `package.json` if its version changed, then run `pnpm install` here to refresh the lockfile.

## Screenshots

User-facing screenshots belong in `.github/screenshots/`. Use fictional data and never capture a real sign-in QR code.

## Agent guidance

Repository rules are in [`.agents/repository.md`](.agents/repository.md).

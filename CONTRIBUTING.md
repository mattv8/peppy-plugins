# Contributing

`main` holds the source of each plugin. The WhatsApp desktop plugin and connector are in development; this repository does not yet publish packages or images.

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

Packaging needs `zip` and a prepared `plugins/whatsapp/desktop/` tree. It writes `artifacts/whatsapp/whatsapp.zip`, with `peppy-plugin.json` at the ZIP root, and `SHA256SUMS`. The package commands fail with "no package yet" until the desktop plugin exists. Validation skips a plugin whose source has not yet landed.

The validator checks the manifest against the plugin contract (id, name, semver, `apiVersion` 1, permissions, https-only origins without IP literals, icon and main, and contribution ids and counts), the asset types by magic bytes, the file, size and path limits, and the packed size when a ZIP exists.

## Releases

Release workflows and publishing are not implemented yet. Do not claim a release exists until its package, checksums and source are available.

## Workflows

`.github/workflows/ci.yml` runs the repository checks. Its Go job checks out Peppy at `PEPPY_REF` and uses a generated `go.work` once the companion connector module exists.

`PEPPY_REF` falls back to `main` when the repository variable is unset. This fallback is temporary: set a pinned tag or SHA before connector work lands.

## Add a plugin

Create `plugins/<id>/` with a user-facing README, license, third-party notices and source. Register its desktop package in `tooling/plugins.js`, add it to the root README and test its package before release. Packages contain `peppy-plugin.json` and `main.js` at their root.

## Plugin notes

### WhatsApp

The desktop plugin is Apache-2.0. The connector is GPL-3.0-or-later and must carry its linked-module notices. The Peppy bridge must not import the WhatsApp dependencies. Implementation, build instructions and dependency inventory will arrive with those components.

## Screenshots

User-facing screenshots belong in `.github/screenshots/`. Use fictional data and never capture a real sign-in QR code.

## Agent guidance

Repository rules are in [`.agents/repository.md`](.agents/repository.md).

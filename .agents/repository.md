# Repository rulings

Read [CONTRIBUTING.md](../CONTRIBUTING.md) before changing tooling or workflows. The root README is for people installing plugins; build and release details belong in CONTRIBUTING.

- The WhatsApp connector is GPL-3.0-or-later; the desktop plugin is Apache-2.0. Preserve third-party notices and keep GPL-linked code out of Peppy's Apache bridge.
- Plugin packages have `peppy-plugin.json` at the ZIP root. Respect the host's package and runtime limits.
- Do not capture real account data, QR codes or credentials in screenshots or tests.
- Plugins cannot send messages. A composer action can only insert text or attach an image for the person to send.
- Never document a feature or release as available before it exists.

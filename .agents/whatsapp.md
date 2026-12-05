# WhatsApp components

- `plugins/whatsapp/desktop` (in development): the desktop plugin, Apache-2.0. It runs inside Peppy's plugin host.
- `plugins/whatsapp/connector` (not yet landed): the connector, GPL-3.0-or-later. It runs beside a self-hosted Peppy server and must carry its linked-module notices.

Keep GPL-linked code out of Peppy's Apache bridge, and keep the WhatsApp dependencies out of the bridge's imports. Each component's licence text and third-party notices arrive with its source.

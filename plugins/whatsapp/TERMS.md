# Terms of use for the Peppy WhatsApp plugin and connector

These terms cover the WhatsApp desktop plugin and the WhatsApp connector in this folder. They are separate from Peppy's Terms of Use. They do not limit the licenses that come with the software.

## What it is

- **Desktop plugin** (`desktop/`), Apache-2.0. It runs inside Peppy desktop. It reads the conversation list and the conversation you have open, on your computer. It asks for no network origins, so it does not connect to any internet address, and it stores nothing.
- **Connector** (`connector/`), GPL-3.0-or-later. It runs on a Peppy server that you or your server operator control. It links a WhatsApp account as a companion device, receives messages, and keeps the account's session in its bridge store on that server. It sends no chat messages on its own: a chat message goes out only when you send it from Peppy. Like any linked device, it exchanges protocol traffic with WhatsApp, such as delivery acknowledgements. The plugin itself cannot send messages, reactions or read receipts.

## Licenses

- Desktop plugin: [full Apache-2.0 text](desktop/LICENSE).
- Connector: [full GPL-3.0 text](connector/LICENSE), and [third-party notices](THIRD_PARTY_NOTICES.md) for the modules it links.
- Summary of both: [LICENSE](LICENSE).

The licenses set your rights to the software. These terms do not add to or reduce them. As both licenses state, the software comes with no warranty.

## Separate from Peppy

This plugin and connector are not covered by Peppy's Terms of Use. The hosted service does not support connectors in this release. Connect only to a server you control.

## WhatsApp

- The connector uses the `whatsmeow` library (`go.mau.fi/whatsmeow`, MPL-2.0). It is an open-source library that is not made or endorsed by WhatsApp or Meta, and it connects as a linked device. See the [third-party notices](THIRD_PARTY_NOTICES.md).
- WhatsApp's Terms of Service apply to your WhatsApp account. WhatsApp may restrict or ban accounts that use third-party clients.
- You are responsible for how you use WhatsApp through this plugin and connector.
- This project is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

## Your data

- **Connector bridge store (your server):** keeps the WhatsApp session in an encrypted store. Your server operator can clean it up as described in [Peppy's connector operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#revoke-and-wipe).
- **Your Peppy vault:** synced chats are stored in your vault. The custody prompt in Peppy explains that the connector worker can decrypt the vault's messages.
- **WhatsApp:** processes the messages you send, under WhatsApp's own terms.
- **Desktop plugin:** reads what is described above and sends nothing.

## Changes and contact

These terms may change with the plugin. Changes appear in this file in the `mattv8/peppy-plugins` repository. Questions and reports go to [GitHub issues](https://github.com/mattv8/peppy-plugins/issues).

# Terms of use for Chats from WhatsApp and the WhatsApp connector

These terms cover the Chats from WhatsApp desktop plugin and the WhatsApp connector in this folder. By installing or using them, you agree to these terms. They are separate from Peppy's Terms of Use. They do not limit the licenses that come with the software.

## What it is

- **Chats from WhatsApp desktop plugin** (`desktop/`), Apache-2.0. It runs inside Peppy desktop. It reads the conversation list and the conversation you have open, on your computer. It asks for no network origins, so it does not connect to any internet address, and it stores nothing.
- **WhatsApp connector** (`connector/`), GPL-3.0-or-later. It runs on a Peppy server that you or your server operator control. It links a WhatsApp account as a companion device, receives messages, and keeps the account's session in its bridge store on that server. It sends no chat messages on its own: a chat message goes out only when you send it from Peppy. Like any linked device, it exchanges protocol traffic with WhatsApp, such as delivery acknowledgements. When you link with a phone number, the connector identifies itself to WhatsApp as "Chrome (Linux)", because WhatsApp accepts only browser names there; your phone may list it under that name. The plugin itself cannot send messages, reactions or read receipts.

## Licenses

- Chats from WhatsApp desktop plugin: [full Apache-2.0 text](desktop/LICENSE).
- WhatsApp connector: [full GPL-3.0 text](connector/LICENSE), and [third-party notices](THIRD_PARTY_NOTICES.md) for the modules it links. The connector's source is GPL-3.0-or-later. The published image's bridge binary links `go.mau.fi/libsignal` (GPL-3.0), so that binary is provided under GPL version 3. Each release's notes say where to get the corresponding source.
- Summary of both: [LICENSE](LICENSE).

The licenses set your rights to the software. These terms do not add to or reduce them. As both licenses state, the software comes with no warranty.

## Separate from Peppy

This plugin and connector are not covered by Peppy's Terms of Use. The hosted service does not support connectors in this release. Connect only to a server you control.

## WhatsApp

- The connector uses the `whatsmeow` library (`go.mau.fi/whatsmeow`, MPL-2.0). It is an open-source library that is not made or endorsed by WhatsApp or Meta, and it connects as a linked device. See the [third-party notices](THIRD_PARTY_NOTICES.md).
- WhatsApp's [Terms of Service](https://www.whatsapp.com/legal/terms-of-service) apply to your WhatsApp account. WhatsApp has not approved this connector. WhatsApp [says](https://faq.whatsapp.com/1217634902127718) that linking an account to an unofficial app violates those terms, and that it may restrict the account, including its ability to link devices, or ban it temporarily or permanently.
- You use the plugin and connector at your own risk. You are responsible for how you use WhatsApp through them, including following WhatsApp's terms and the law. Use them for your own personal chats, not for bulk or automated messaging.
- To the extent the law allows, the Peppy project is not liable for loss that comes from using them, including a restricted or banned WhatsApp account or lost messages, and it cannot restore an account.
- This project is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

## Your data

- **Connector bridge store (your server):** keeps the WhatsApp session in an encrypted store. When you link an account, the connector also imports recent messages from its history. Your server operator can clean it up as described in [Peppy's connector operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#revoke-and-wipe).
- **Your Peppy vault:** synced chats are stored in your vault. The custody prompt in Peppy explains that the connector worker can decrypt the vault's messages.
- **WhatsApp:** sees the connector as a linked device on your account, together with your server's IP address, and handles the delivery of the messages it sends and receives, under WhatsApp's own terms and privacy policy.
- **Other people's data:** synced chats contain other people's messages, names, phone numbers, group memberships and media. You are responsible for having the right to keep them on your server. The Peppy project receives none of it.
- **Desktop plugin:** reads what is described above and sends nothing.

## Changes and contact

These terms may change with the plugin. Changes appear in this file in the `mattv8/peppy-plugins` repository. Questions and reports go to [GitHub issues](https://github.com/mattv8/peppy-plugins/issues).

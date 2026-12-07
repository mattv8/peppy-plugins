# Chats from WhatsApp

This project is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

The connector is an unofficial WhatsApp client that WhatsApp has not approved. WhatsApp says that linking an account to an unofficial app violates its Terms of Service, and it may restrict or ban the account. Read the [terms of use](TERMS.md) before you link an account.

The experimental WhatsApp connector brings chats into Peppy's inbox from a self-hosted server. The separate desktop plugin adds a WhatsApp view and a Chat info tab. The hosted service does not support connectors in this release.

## Install and connect

### Add the server package

Ask your server operator to follow [Peppy's connector plugin guide](https://peppy.pro/docs/self-host/connector-plugins).

### Install the desktop plugin

In Peppy desktop, open **Settings → Plugins → Add plugin → GitHub link…** and enter `https://github.com/mattv8/peppy-plugins#whatsapp`. Review its permissions and network addresses before allowing it: a plugin can send what it reads to those addresses. Peppy asks for approval before a new plugin runs and when an update adds permissions or origins. Plugins are unavailable in the browser and the Mac App Store build. Peppy shows **Update available** for a plugin installed from a link when a newer release exists.

The vault owner turns on **Settings → Connected apps** and consents to the custody prompt: the connector worker can decrypt the whole vault. Connect only on a server you control. Choose **Add account** under WhatsApp. In WhatsApp on your phone, open **Linked devices**, choose to link a device, and scan the QR code in Peppy. Keep the window open until your phone says it is linked.

## Use and disconnect

WhatsApp chats appear beside texts in the inbox. The plugin's **WhatsApp** view lists conversations and unread counts; select one to open it. **Chat info** appears only on WhatsApp conversations and shows the network, group status, participants in the latest page and that page's message count.

Network chats are read-only in the browser and absent from phone apps. Plugins cannot send messages, reactions or read receipts. Every non-revoked vault device must publish its network capability on unlock before the worker applies network messages or sends. One worker serves one vault.

Sign out an account in **Settings → Connected apps**, or choose **Turn off connected apps** to revoke the connector and sign out its accounts. Before re-enabling, the operator must clean up the bridge store; see [Peppy's operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#revoke-and-wipe). To remove the desktop plugin, open **Settings → Plugins → Details → Remove**.

## Licenses

The [connector](connector/LICENSE) is GPL-3.0-or-later; its [third-party notices](THIRD_PARTY_NOTICES.md) cover linked modules. The [desktop plugin](desktop/LICENSE) is Apache-2.0. A [summary](LICENSE) lists both.

For corresponding source, see the [release notes](https://github.com/mattv8/peppy-plugins/releases) and `server/SOURCE` in the package.

## Terms

The plugin and connector have their own [terms of use](TERMS.md), separate from Peppy's Terms of Use.

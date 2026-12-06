# Chats from WhatsApp

Adds a WhatsApp view and a Chat info tab to Peppy's desktop app:

- **WhatsApp** view: your WhatsApp conversations with unread counts. Click one to open it.
- **Chat info** tab: appears only on WhatsApp conversations. It shows the network, whether it is a group, the participants in the latest page of messages, and how many messages that page holds.

## Permissions

- `conversations:list`: reads conversation titles, unread counts and network labels.
- `messages:read:open`: reads the latest messages of the conversation you have open, only to count them and list sender names. Message text is not shown.

The plugin asks for no network origins, sends nothing and stores nothing.

## Install

In Peppy desktop, open **Settings → Plugins → Add plugin**, pick the folder or `whatsapp.zip`, and review the permissions before allowing it. Peppy asks for your approval before a new plugin runs, and again when an update adds permissions or origins. Each release also has a detached signature, `whatsapp.zip.sig`, which self-hosted servers verify. The desktop does not check it. Plugins are not available in the browser or the Mac App Store build.

WhatsApp needs a connector on a self-hosted server; the hosted service does not support connectors in this release. The vault owner turns on **Settings → Connected apps** and reviews the custody prompt: the worker can decrypt the vault's messages. Choose **Add account** under WhatsApp, then open **Linked devices** in WhatsApp on your phone and scan the QR code in Peppy. Keep the window open until the phone says it is linked.

WhatsApp chats appear beside texts in the inbox. Network chats are read-only in the browser and absent from phone apps. Plugins cannot send messages, reactions or read receipts.

To sign out, use **Settings → Connected apps**. Turning off connected apps revokes the connector and signs out its accounts. To remove this plugin, choose **Details → Remove** in **Settings → Plugins**.

## WhatsApp

The connector is an unofficial WhatsApp client that WhatsApp has not approved. WhatsApp says that linking an account to an unofficial app violates its Terms of Service, and it may restrict or ban the account. Read the [terms of use](https://github.com/mattv8/peppy-plugins/blob/main/plugins/whatsapp/TERMS.md) before you link an account.

This plugin is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

## Licence

Apache-2.0, see [LICENSE](LICENSE).

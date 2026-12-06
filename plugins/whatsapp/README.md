# Chats from WhatsApp

This project is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

The connector is an unofficial WhatsApp client that WhatsApp has not approved. WhatsApp says that linking an account to an unofficial app violates its Terms of Service, and it may restrict or ban the account. Read the [terms of use](TERMS.md) before you link an account.

The experimental WhatsApp connector brings chats into Peppy's inbox from a self-hosted server. The separate desktop plugin adds a WhatsApp view and a Chat info tab. The hosted service does not support connectors in this release.

## Install and connect

### Add the server package

Follow [server setup](../../README.md#add-the-connector-to-your-server) to put the WhatsApp package in your server's plugin folder and add its `plugins.json` entry. Pin `whatsapp.zip` by the SHA-256 in `whatsapp.zip.sha256`, or use a `url` entry (with `"network": "whatsapp"`) to follow signed releases.

The server needs a Linux host with the Landlock filesystem fence: Linux 5.13 or newer, with Landlock enabled. Without it, the bridge leaves the plugin out and logs why.

To check a downloaded package, use the release's `whatsapp.zip.sig` and this repository's `cosign.pub`:

```sh
cosign verify-blob --key cosign.pub --signature whatsapp.zip.sig --insecure-ignore-tlog=true whatsapp.zip
```

The release notes say which licences apply to the package and where to get its source.

If you ran the 0.1.0 image, existing links move over automatically on first start, once the 0.2.0 package runs from the `url` entry, which needs `"network": "whatsapp"`. Then stop using the WhatsApp image tag.

### Install the desktop plugin

In Peppy desktop, open **Settings → Plugins → Add plugin → GitHub link…** and enter `https://github.com/mattv8/peppy-plugins#whatsapp`. Review its permissions before allowing it. Peppy asks for your approval before a new plugin runs; plugins are unavailable in the browser and the Mac App Store build. Peppy shows **Update available** for a plugin installed from a link when a newer release exists.

The vault owner turns on **Settings → Connected apps** and reviews the custody prompt: the connector worker can decrypt the vault's messages. Choose **Add account** under WhatsApp. In WhatsApp on your phone, open **Linked devices**, choose to link a device, and scan the QR code in Peppy. Keep the window open until your phone says it is linked.

## Use and disconnect

WhatsApp chats appear beside texts in the inbox. The plugin's **WhatsApp** view lists conversations and unread counts; select one to open it. **Chat info** appears only on WhatsApp conversations and shows the network, group status, participants in the latest page and that page's message count.

Network chats are read-only in the browser and absent from phone apps. Plugins cannot send messages, reactions or read receipts. Every non-revoked vault device must publish its network capability on unlock before the worker applies network messages or sends. One worker serves one vault.

Sign out an account in **Settings → Connected apps**, or choose **Turn off connected apps** to revoke the connector and sign out its accounts. Before re-enabling, the operator must clean up the bridge store; see [Peppy's operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#revoke-and-wipe). To remove the desktop plugin, open **Settings → Plugins → Details → Remove**.

## Licenses

The [connector](connector/LICENSE) is GPL-3.0-or-later; its [third-party notices](THIRD_PARTY_NOTICES.md) cover linked modules. The [desktop plugin](desktop/LICENSE) is Apache-2.0. A [summary](LICENSE) lists both.

## Terms

The plugin and connector have their own [terms of use](TERMS.md), separate from Peppy's Terms of Use.

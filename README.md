# Peppy plugins

Plugins and network connectors for [Peppy](https://github.com/mattv8/peppy). A desktop plugin adds views in Peppy; a connector runs beside a self-hosted server. Both are experimental.

## Plugins

| Plugin | What it adds | Needs |
| --- | --- | --- |
| [Chats from WhatsApp](plugins/whatsapp/README.md) | A WhatsApp view and Chat info tab | Peppy desktop and a self-hosted server with the WhatsApp connector |

Each plugin has its own licence and [terms of use](plugins/whatsapp/TERMS.md), separate from Peppy's Terms of Use.

## Add a plugin

### Install the plugin from GitHub

In Peppy desktop, open **Settings → Plugins → Add plugin → GitHub link…** and enter `https://github.com/mattv8/peppy-plugins#whatsapp`. For a plugin installed from a link, Peppy shows **Update available** when a newer release exists. Plugins run on this computer only; they are not available in the browser or the Mac App Store build.

You can also download `whatsapp.zip` from the latest `whatsapp-v*` [release](https://github.com/mattv8/peppy-plugins/releases) and choose it with **Add plugin**, or build it from source as described in [CONTRIBUTING](CONTRIBUTING.md#build-the-whatsapp-package).

Review the requested permissions and network addresses before allowing the plugin. A plugin with read access and network addresses can send what it reads to those addresses. Peppy asks for approval before a new plugin runs and when an update adds permissions or origins.

<img src=".github/screenshots/plugins-settings.png" width="740" alt="Plugin settings showing Chats from WhatsApp enabled alongside other plugins, with Add plugin and Details buttons">

## Add the connector to your server

The hosted service does not support connectors in this release.

Ask your server operator to set up the WhatsApp connector using [Peppy's connector plugin guide](https://peppy.pro/docs/self-host/connector-plugins).

## WhatsApp

This project is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

The connector is an unofficial WhatsApp client that WhatsApp has not approved. WhatsApp says that linking an account to an unofficial app violates its Terms of Service, and it may restrict or ban the account. Read the [terms of use](plugins/whatsapp/TERMS.md) before you link an account.

After your server operator sets up the connector, the vault owner can turn on **Settings → Connected apps** in Peppy desktop and consent to the custody prompt. The connector worker can decrypt the whole vault. Connect only on a server you control.

<img src=".github/screenshots/connected-apps.png" width="740" alt="Connected apps showing WhatsApp accounts, one connected and one needing sign-in">

Choose **Add account** for WhatsApp. On your phone, open WhatsApp, go to **Linked devices**, choose to link a device and scan the QR code in Peppy. Keep the window open until your phone says it is linked. The screenshot uses a fixture QR code.

<img src=".github/screenshots/sign-in-qr.png" width="740" alt="Add a WhatsApp account dialog with a fixture QR code and instructions to link a device">

WhatsApp chats appear beside texts in the inbox. Network chats are read-only in the browser and do not appear in phone apps.

<img src=".github/screenshots/inbox.png" width="740" alt="Peppy inbox with WhatsApp conversations Ana Ruiz and Weekend plans among text conversations">

<img src=".github/screenshots/conversation.png" width="740" alt="A WhatsApp conversation with Ana Ruiz open beside the mixed inbox">

The desktop plugin adds a **WhatsApp** view listing conversations and unread counts. Select one to open it. Its **Chat info** tab appears only on WhatsApp conversations and shows the network, whether the chat is a group, participants in the latest page and that page's message count.

<img src=".github/screenshots/whatsapp-view.png" width="740" alt="Chats from WhatsApp plugin view listing Ana Ruiz, Weekend plans and Bakery orders">

<img src=".github/screenshots/chat-info.png" width="740" alt="Chat info for the Weekend plans WhatsApp group showing participants and the latest page's message count">

To sign out one account, choose **Sign out** beside it in Connected apps. To turn off the connector for the vault, choose **Turn off connected apps** there. This revokes its device and signs out its accounts. Before re-enabling it, the server operator must clean up the bridge store as described in the [operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#revoke-and-wipe).

Each non-revoked vault device must publish its network capability on unlock before the worker applies network messages or sends. Update older devices, including phone apps. One worker serves one vault. Plugins cannot send messages, reactions or read receipts.

## Troubleshooting

- **Connector unavailable:** ask your server operator to check the [operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#verify) for health and log checks.
- **Account needs sign-in:** choose **Sign in again** in Connected apps.
- **Chats do not update:** unlock each non-revoked device on a current build so it publishes its network capability.
- **Plugin stopped:** in **Settings → Plugins**, choose **Reload**. If Peppy cannot verify its files, add it again to review its access.

## Remove a plugin

In **Settings → Plugins**, choose **Details** beside the plugin, then **Remove** and confirm. Removing the desktop plugin does not turn off Connected apps; manage the connector in **Settings → Connected apps**.

# Peppy plugins

Plugins and network connectors for [Peppy](https://github.com/mattv8/peppy). A desktop plugin adds views in Peppy; a connector runs beside a self-hosted server. Both are experimental.

## Plugins

| Plugin | What it adds | Needs |
| --- | --- | --- |
| [Chats from WhatsApp](plugins/whatsapp/README.md) | A WhatsApp view and Chat info tab | Peppy desktop and a self-hosted server with the WhatsApp connector |

Each plugin has its own licence and [terms of use](plugins/whatsapp/TERMS.md), separate from Peppy's Terms of Use.

## Add a plugin

### Install the plugin from GitHub

In Peppy desktop, open **Settings → Plugins → Add plugin → GitHub link…** and enter `https://github.com/mattv8/peppy-plugins#whatsapp`. For a plugin installed from a link, Peppy shows **Update available** when a newer release exists.

You can also download `whatsapp.zip` from the latest `whatsapp-v*` [release](https://github.com/mattv8/peppy-plugins/releases) and choose it with **Add plugin**, or build it from source as described in [CONTRIBUTING](CONTRIBUTING.md#build-the-whatsapp-package).

Review the requested permissions and network addresses before allowing the plugin. A plugin with read access and network addresses can send what it reads to those addresses.

Peppy asks for approval before a new plugin runs, and again when an update adds permissions or origins. Each release also has a detached signature that self-hosted servers verify; the desktop does not check it. Plugins run on this computer only; they are not available in the browser or the Mac App Store build.

<img src=".github/screenshots/plugins-settings.png" width="740" alt="Plugin settings showing Chats from WhatsApp enabled alongside other plugins, with Add plugin and Details buttons">

## Add the connector to your server

The hosted service does not support connectors in this release.

The connector runs plugin packages from a folder on your server. Put the package and `plugins.json` in a host folder, and set `PEPPY_CONNECTOR_PLUGIN_HOST_DIR` to its absolute path. The overlay mounts it read-only at `/opt/peppy-connector/plugins`. The bridge runs as UID 10002, so make the folder readable by it, for example with `chmod -R a+rX <folder>`.

Add one entry for the WhatsApp plugin to `plugins.json`. Use a `file` entry to pin one package by SHA-256:

```json
{
  "schema": 1,
  "plugins": [
    { "file": "whatsapp.zip", "sha256": "<64 hex characters from whatsapp.zip.sha256>" }
  ]
}
```

Or use a `url` entry to follow the repository's signed releases. Copy the repository's `cosign.pub` into the folder, and set `publisherKey` to the copied file's name:

```json
{
  "schema": 1,
  "plugins": [
    {
      "id": "pro.peppy.whatsapp",
      "network": "whatsapp",
      "url": "https://github.com/mattv8/peppy-plugins#whatsapp",
      "publisherKey": "cosign.pub"
    }
  ]
}
```

A `file` entry is pinned by SHA-256. A `url` entry updates itself to newer signed releases of the same major version, and returns to the last good version if one fails. A `url` entry requires `"network": "whatsapp"`.

Plugins need a Linux host with the Landlock filesystem fence: Linux 5.13 or newer, with Landlock enabled. Without it, the bridge leaves the plugins out and logs why.

Add Peppy's connector overlay to your existing Compose files. From the Peppy checkout, `--wait` returns only once every service reports healthy, including the bridge:

```sh
docker compose -f docker-compose.yml -f infra/compose/compose.connector.yml up -d --wait
```

See [Peppy's connector operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md) for deployment, verification, disabling and store cleanup.

### Upgrading from the 0.1.0 image

WhatsApp 0.1.0 shipped as a container image. Existing links move over automatically on first start, once the 0.2.0 package runs from the `url` entry above, which needs `"network": "whatsapp"`. Then stop using the WhatsApp image tag.

## WhatsApp

This project is not affiliated with, sponsored by or endorsed by WhatsApp or Meta. WhatsApp is a trademark of Meta Platforms, Inc. or its affiliates.

The connector is an unofficial WhatsApp client that WhatsApp has not approved. WhatsApp says that linking an account to an unofficial app violates its Terms of Service, and it may restrict or ban the account. Read the [terms of use](plugins/whatsapp/TERMS.md) before you link an account.

After your server operator sets up the connector, the vault owner can turn on **Settings → Connected apps** in Peppy desktop. The custody prompt explains that the connector worker can decrypt the vault's messages. Connect only on a server you control.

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

- **Connector unavailable:** ask your server operator to check `docker compose ps connector-bridge` and `docker compose logs connector-bridge` with the same Compose files. See the [operations guide](https://github.com/mattv8/peppy/blob/production/services/connector/README.md#verify).
- **Account needs sign-in:** choose **Sign in again** in Connected apps.
- **Chats do not update:** unlock each non-revoked device on a current build so it publishes its network capability.
- **Plugin stopped:** in **Settings → Plugins**, choose **Reload**. If Peppy cannot verify its files, add it again to review its access.

## Remove a plugin

In **Settings → Plugins**, choose **Details** beside the plugin, then **Remove** and confirm. Removing the desktop plugin does not turn off Connected apps; manage the connector in **Settings → Connected apps**.

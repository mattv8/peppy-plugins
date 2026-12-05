# Peppy plugins

Plugins and network connectors for [Peppy](https://github.com/mattv8/peppy). The desktop plugin and server connector are separate: the plugin adds views in Peppy, while the connector runs beside a self-hosted server.

## Plugins

| Plugin | What it adds | Needs |
| --- | --- | --- |
| [WhatsApp](plugins/whatsapp/README.md) (in development) | A WhatsApp view and Chat info tab | Peppy desktop; a self-hosted server with the WhatsApp connector |

## Add a plugin

When a package is available, open **Settings → Plugins → Add plugin** in Peppy desktop and choose its folder or ZIP. Review the requested permissions before allowing it. A plugin with read access and network addresses can send what it reads to those addresses.

Plugins are not available in the browser or the Mac App Store build.

## Add the connector to your server

The WhatsApp connector is in development. Server setup and image instructions will be added here when the connector is ready. After the operator sets it up, the vault owner can sign in from **Settings → Connected apps**.

## WhatsApp

The desktop plugin and connector are not yet available. Install, sign-in, screenshots and troubleshooting instructions will follow in the [WhatsApp README](plugins/whatsapp/README.md).

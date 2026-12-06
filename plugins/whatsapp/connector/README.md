# WhatsApp connector (developer notes)

Go module `github.com/mattv8/peppy-plugins/plugins/whatsapp/connector`, licensed GPL-3.0-or-later
because it links whatsmeow (MPL-2.0) and libsignal (GPL-3.0). Peppy's Apache bridge imports none of
it.

## Install

Operators install the package from the root README: [Add the connector to your server](../../../README.md#add-the-connector-to-your-server). The package's `server/` folder holds the program, its licence files and notices. Build steps and the package flow are in [CONTRIBUTING](../../../CONTRIBUTING.md#build-the-whatsapp-package).

## Build against a Peppy checkout

```sh
cd /path/to/peppy-plugins
PEPPY_SRC=/path/to/peppy tooling/go-work.sh
cd plugins/whatsapp/connector
go test -race -count=1 ./...
go build ./cmd/peppy-network-whatsapp
```

`tooling/go-work.sh` writes the gitignored `go.work`; `go.work.example` shows its shape. The
SQLCipher driver needs cgo.

## Layout

- `whatsapp/`: the network. `network.go` covers the lifecycle, account index, pause queue and
  connection states; `client.go` is the whatsmeow adapter; `login.go` runs the QR and pairing-code
  flows; `ids.go` holds JID and phone helpers.
- Implemented features: linking by QR or phone-number code; inbound messages, edits, revokes and
  reactions; history import (bounded); media download (bounded); text sends with reply quotes,
  refusing broadcast, status and newsletter chats. `inbound.go`, `history.go`, `media.go` and
  `send.go` hold that work.
- `cmd/peppy-network-whatsapp`: the plugin program (`sdk.Serve`) for the WhatsApp network.
- `Dockerfile`: builds the package's `server/` folder against a Peppy checkout (see the header of
  the file).

# Third-party notices

The WhatsApp connector (`connector/`) is licensed GPL-3.0-or-later (see `LICENSE`). Its binary links
the modules below. `connector/license-inventory.json` records each module's version, licence family and
the SHA-256 of its licence file; `tooling/check-go-licenses.sh` fails the build when the inventory,
the build list or any licence text disagrees.

## Copyleft and linked licences

- **`go.mau.fi/libsignal` v0.2.3, GPL-3.0.** Linked through whatsmeow's Signal protocol code. It is
  the reason the connector binary is under the GPL. The module gives the GPL version 3 text without
  "or any later version", so the binary as a whole is provided under version 3; the connector's own
  source stays GPL-3.0-or-later. Its licence text is in the module's `LICENSE`.
- **`go.mau.fi/whatsmeow` and `go.mau.fi/util`, MPL-2.0.** Modifications to MPL-covered files must
  stay available under MPL-2.0. The whatsmeow modifications remain MPL-2.0. The unmodified source is
  https://github.com/tulir/whatsmeow at the version pinned in `connector/go.mod`; the patch is
  `plugins/whatsapp/connector/whatsmeow-send-safety.patch` in https://github.com/mattv8/peppy-plugins.
- **`github.com/mutecomm/go-sqlcipher/v4` v4.4.2, MIT AND BSD-3-Clause AND Unlicense.** The SQLCipher
  driver the host store links. Its licence text is in the module's `LICENSE`.
- **`gopkg.in/yaml.v3` v3.0.1, dual MIT / Apache-2.0.** Recorded as both terms, the stricter reading.

The desktop plugin (`desktop/`) is Apache-2.0 and does not link any of these modules. Peppy's
Apache-2.0 bridge host module shares dependencies such as SQLCipher, but does not link the
WhatsApp-specific GPL dependencies (see `services/connector/bridge/check-licenses.sh`).

## Build list

Every module in `go list -m all`, minus the Peppy host module and the connector itself, is listed
below. Some modules (test helpers and modules required only by other modules' tests) are in the build
list but are not linked into the binary; they are listed anyway so the inventory is exact.

Full licence texts ship inside each module's source; the inventory names the file per module. The
connector image carries a copy of the licence files of every module linked into the bridge binary
under `/usr/share/doc/peppy-connector-whatsapp/licenses/`.

| Module | Version | Licence |
| --- | --- | --- |
| `filippo.io/edwards25519` | `v1.2.0` | BSD-3-Clause |
| `github.com/DATA-DOG/go-sqlmock` | `v1.5.2` | BSD-3-Clause |
| `github.com/agnivade/levenshtein` | `v1.2.1` | MIT |
| `github.com/andreyvit/diff` | `v0.0.0-20170406064948-c7f18ee00883` | MIT |
| `github.com/beeper/argo-go` | `v1.1.2` | MIT |
| `github.com/coder/websocket` | `v1.8.15` | ISC |
| `github.com/coreos/go-systemd/v22` | `v22.7.0` | Apache-2.0 |
| `github.com/davecgh/go-spew` | `v1.1.1` | ISC |
| `github.com/elliotchance/orderedmap/v3` | `v3.1.0` | MIT |
| `github.com/golang/protobuf` | `v1.5.0` | BSD-3-Clause |
| `github.com/google/go-cmp` | `v0.7.0` | BSD-3-Clause |
| `github.com/google/uuid` | `v1.6.0` | BSD-3-Clause |
| `github.com/mattn/go-colorable` | `v0.1.14` | MIT |
| `github.com/mattn/go-isatty` | `v0.0.20` | MIT |
| `github.com/mattn/go-sqlite3` | `v1.14.53` | MIT |
| `github.com/mutecomm/go-sqlcipher/v4` | `v4.4.2` | MIT AND BSD-3-Clause AND Unlicense |
| `github.com/petermattis/goid` | `v0.0.0-20261109124353-7cfa343ad0ab` | Apache-2.0 |
| `github.com/pkg/errors` | `v0.9.1` | BSD-2-Clause |
| `github.com/pmezard/go-difflib` | `v1.0.0` | BSD-3-Clause |
| `github.com/rs/xid` | `v1.6.0` | MIT |
| `github.com/rs/zerolog` | `v1.35.1` | MIT |
| `github.com/sergi/go-diff` | `v1.3.1` | MIT |
| `github.com/stretchr/objx` | `v0.1.0` | MIT |
| `github.com/stretchr/testify` | `v1.12.0` | MIT |
| `github.com/vektah/gqlparser/v2` | `v2.5.27` | MIT |
| `go.mau.fi/libsignal` | `v0.2.3` | GPL-3.0 |
| `go.mau.fi/util` | `v0.11.1` | MPL-2.0 |
| `go.mau.fi/whatsmeow` | `v0.0.0-20261202155347-f9f3b1a41006` | MPL-2.0 |
| `golang.org/x/crypto` | `v0.59.0` | BSD-3-Clause |
| `golang.org/x/exp` | `v0.0.0-20261113113407-e3970619a1a4` | BSD-3-Clause |
| `golang.org/x/mod` | `v0.43.0` | BSD-3-Clause |
| `golang.org/x/net` | `v0.62.0` | BSD-3-Clause |
| `golang.org/x/sync` | `v0.25.0` | BSD-3-Clause |
| `golang.org/x/sys` | `v0.50.0` | BSD-3-Clause |
| `golang.org/x/term` | `v0.48.0` | BSD-3-Clause |
| `golang.org/x/text` | `v0.44.0` | BSD-3-Clause |
| `golang.org/x/tools` | `v0.52.0` | BSD-3-Clause |
| `google.golang.org/protobuf` | `v1.36.12` | BSD-3-Clause |
| `gopkg.in/yaml.v3` | `v3.0.1` | Apache-2.0 AND MIT |

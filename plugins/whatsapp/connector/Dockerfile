# syntax=docker/dockerfile:1
#
# Builds the WhatsApp connector bridge on top of a Peppy connector image.
#
#   docker build \
#     --build-context peppy=/path/to/peppy \
#     --build-arg PEPPY_CONNECTOR_IMAGE=<peppy connector image> \
#     -f plugins/whatsapp/connector/Dockerfile \
#     -t peppy-connector-whatsapp .
#
# Run from the repository root of peppy-plugins. The named context "peppy" is the Peppy checkout;
# its services/connector/bridge module is built through a workspace, so no pseudo-version is used.
# CGO is required for the SQLCipher driver the host store links.

ARG PEPPY_CONNECTOR_IMAGE

# The build stage must match the Peppy connector image's Go toolchain and Debian release, so the CGO
# binary links against the runtime glibc. Keep it in sync with infra/docker/connector.Dockerfile.
FROM golang:1.27.3-bookworm@sha256:dc0963f32053e4bc451d24d87e3892d42d01021b61f093e98eb95c0352bb84b0 AS build
WORKDIR /work
COPY --from=peppy services/connector/bridge /work/peppy/services/connector/bridge
COPY . /work/companion
WORKDIR /work/companion/plugins/whatsapp/connector
RUN printf 'go 1.26.0\n\nuse (\n\t.\n\t/work/peppy/services/connector/bridge\n)\n' > go.work \
 && sh prepare-whatsmeow.sh \
 && CGO_ENABLED=1 go build -trimpath -o /out/peppy-connector-bridge-whatsapp ./cmd/peppy-connector-bridge-whatsapp

ARG COMPANION_REVISION
ARG PEPPY_REVISION
RUN <<'EOF'
set -eu
mkdir -p /out/licenses
cp "$(go env GOROOT)/LICENSE" /out/licenses/go-LICENSE
go list -deps -f '{{with .Module}}{{.Path}} {{.Dir}}{{end}}' ./cmd/peppy-connector-bridge-whatsapp > /out/linked-modules.unsorted
sort -u /out/linked-modules.unsorted > /out/linked-modules
rm /out/linked-modules.unsorted
while read -r path dir; do
  [ -n "$path" ] || continue
  case "$path" in
    github.com/mattv8/peppy-plugins/plugins/whatsapp/connector) continue ;;
  esac
  destination="/out/licenses/$path"
  mkdir -p "$destination"
  if [ "$path" = github.com/mattv8/peppy/services/connector/bridge ]; then
    cp /work/companion/plugins/whatsapp/desktop/LICENSE "$destination/Apache-2.0.txt"
    continue
  fi
  license=$(python3 -c 'import json, sys; entries = [e["licenseFile"] for e in json.load(open(sys.argv[1]))["modules"] if e["path"] == sys.argv[2]]; assert len(entries) == 1; print(entries[0])' license-inventory.json "$path")
  [ -s "$dir/$license" ] || { echo "Missing or empty inventory licence $path/$license" >&2; exit 1; }
  cp "$dir/$license" "$destination/"
  find "$dir" -maxdepth 1 -type f \
    \( -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'PATENTS*' \) -exec cp -t "$destination" {} +
  if [ "$path" = github.com/mutecomm/go-sqlcipher/v4 ]; then
    awk '/Begin file crypto.c/ { found=1; next } found && /^\/\*/ { block=1 } block { print } block && /^\*\// { complete=1; exit } END { if (!complete) exit 1 }' "$dir/sqlite3.c" > "$destination/ZETETIC-NOTICE"
    grep -q 'Copyright.*ZETETIC LLC' "$destination/ZETETIC-NOTICE"
    grep -q 'Redistribution and use' "$destination/ZETETIC-NOTICE"
    grep -q 'EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE' "$destination/ZETETIC-NOTICE"
  fi
done < /out/linked-modules

if [ -z "${COMPANION_REVISION:-}" ] || [ -z "${PEPPY_REVISION:-}" ]; then
  printf '%s\n\n' 'Local build: find the companion revision in the org.opencontainers.image.revision label when set; otherwise use the source checkout. See https://github.com/mattv8/peppy-plugins and https://github.com/mattv8/peppy for source.' > /out/SOURCE
  COMPANION_REVISION=${COMPANION_REVISION:-'<companion-revision>'}
  PEPPY_REVISION=${PEPPY_REVISION:-'<peppy-revision>'}
else
  : > /out/SOURCE
fi
sed -e "s|@COMPANION_REVISION@|$COMPANION_REVISION|g" \
    -e "s|@PEPPY_REVISION@|$PEPPY_REVISION|g" SOURCE.md.in >> /out/SOURCE
EOF

FROM ${PEPPY_CONNECTOR_IMAGE} AS debian-sources
COPY --from=build /work/companion/plugins/whatsapp/connector/debian-source-packages.sh /tmp/debian-source-packages.sh
RUN sh /tmp/debian-source-packages.sh > /tmp/debian-source-packages.txt

FROM ${PEPPY_CONNECTOR_IMAGE}
COPY --from=debian-sources /tmp/debian-source-packages.txt /usr/share/doc/peppy-connector-whatsapp/debian-source-packages.txt
COPY --from=build /out/peppy-connector-bridge-whatsapp /usr/local/bin/peppy-connector-bridge
# Fail the build when the bridge cannot load its shared libraries or glibc symbols on this base.
RUN out="$(ldd /usr/local/bin/peppy-connector-bridge 2>&1)"; printf '%s\n' "$out"; \
    if printf '%s\n' "$out" | grep -q 'not found'; then echo "peppy-connector-bridge has unresolved libraries" >&2; exit 1; fi
# Ship the licences and source directions alongside the bridge.
COPY --from=build /work/companion/plugins/whatsapp/connector/LICENSE /usr/share/doc/peppy-connector-whatsapp/COPYING
COPY --from=build /work/companion/plugins/whatsapp/LICENSE /usr/share/doc/peppy-connector-whatsapp/LICENSE
COPY --from=build /work/companion/plugins/whatsapp/THIRD_PARTY_NOTICES.md /usr/share/doc/peppy-connector-whatsapp/THIRD_PARTY_NOTICES.md
COPY --from=build /out/licenses /usr/share/doc/peppy-connector-whatsapp/licenses/
COPY --from=build /out/SOURCE /usr/share/doc/peppy-connector-whatsapp/SOURCE
COPY --from=build /work/companion/plugins/whatsapp/connector/whatsmeow-send-safety.patch /usr/share/doc/peppy-connector-whatsapp/whatsmeow-send-safety.patch

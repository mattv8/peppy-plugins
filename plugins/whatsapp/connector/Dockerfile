# syntax=docker/dockerfile:1
#
# Builds the WhatsApp network plugin's server tree: the program, its licences, source and notices.
#
#   docker buildx build \
#     --build-context peppy=/path/to/peppy \
#     --platform linux/arm64 \
#     -f plugins/whatsapp/connector/Dockerfile \
#     --output type=local,dest=/path/to/out .
#
# Run from the repository root of peppy-plugins. The named context "peppy" is the Peppy checkout;
# its services/connector/bridge module is built through a workspace, so no pseudo-version is used.
# The output is <dest>/server/, which the packager adds to the plugin ZIP beside the desktop files.
# CGO is required for the SQLCipher driver the host store links.
# Local builds keep placeholder revisions in server/SOURCE unless both COMPANION_REVISION and
# PEPPY_REVISION build args are set; see CONTRIBUTING.md. Published builds attach the source archive.

# The build stage must match the Peppy connector's Go toolchain and Debian release, so the CGO
# program links against the glibc of the runtime base. Keep it in sync with infra/docker/connector.Dockerfile.
FROM golang:1.27.3-bookworm@sha256:dc0963f32053e4bc451d24d87e3892d42d01021b61f093e98eb95c0352bb84b0 AS build
ARG TARGETOS TARGETARCH
WORKDIR /work
COPY --from=peppy services/connector/bridge /work/peppy/services/connector/bridge
COPY . /work/companion
WORKDIR /work/companion/plugins/whatsapp/connector
RUN printf 'go 1.26.0\n\nuse (\n\t.\n\t/work/peppy/services/connector/bridge\n)\n' > go.work \
 && sh prepare-whatsmeow.sh \
 && mkdir -p "/out/server/bin/${TARGETOS}-${TARGETARCH}" \
 && GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -buildid=" \
      -o "/out/server/bin/${TARGETOS}-${TARGETARCH}/peppy-network-whatsapp" ./cmd/peppy-network-whatsapp

ARG COMPANION_REVISION
ARG PEPPY_REVISION
RUN <<'SCRIPT'
set -eu
mkdir -p /out/server/licenses
cp "$(go env GOROOT)/LICENSE" /out/server/licenses/go-LICENSE
go list -deps -f '{{with .Module}}{{.Path}} {{.Dir}}{{end}}' ./cmd/peppy-network-whatsapp > /out/linked-modules.unsorted
sort -u /out/linked-modules.unsorted > /out/linked-modules
rm /out/linked-modules.unsorted
while read -r path dir; do
  [ -n "$path" ] || continue
  case "$path" in
    github.com/mattv8/peppy-plugins/plugins/whatsapp/connector) continue ;;
  esac
  destination="/out/server/licenses/$path"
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

cp LICENSE /out/server/COPYING
cp /work/companion/plugins/whatsapp/LICENSE /out/server/LICENSE
cp /work/companion/plugins/whatsapp/THIRD_PARTY_NOTICES.md /out/server/THIRD_PARTY_NOTICES.md
cp whatsmeow-send-safety.patch /out/server/whatsmeow-send-safety.patch

if [ -z "${COMPANION_REVISION:-}" ] || [ -z "${PEPPY_REVISION:-}" ]; then
  printf '%s\n\n' 'Local build: this export has no image revision label. The source is the peppy-plugins checkout (https://github.com/mattv8/peppy-plugins) and the Peppy checkout (https://github.com/mattv8/peppy) you built from; keep both checkouts, or pass the COMPANION_REVISION and PEPPY_REVISION build args to record their revisions.' > /out/server/SOURCE
  COMPANION_REVISION=${COMPANION_REVISION:-'<companion-revision>'}
  PEPPY_REVISION=${PEPPY_REVISION:-'<peppy-revision>'}
else
  : > /out/server/SOURCE
fi
sed -e "s|@COMPANION_REVISION@|$COMPANION_REVISION|g" \
    -e "s|@PEPPY_REVISION@|$PEPPY_REVISION|g" SOURCE.md.in >> /out/server/SOURCE
SCRIPT

# The check stage proves the program resolves its shared libraries on the runtime base. The final
# stage copies /server from this stage, not from the build stage, so the output exists only when this
# stage's ldd step has succeeded: BuildKit cannot skip the guard. Nothing from this stage but /server ships.
FROM debian:bookworm-slim@sha256:3783cc01769c7b2b1b83a5c5ad96c815348e28ed7da68e2e3687004faa906251 AS check
ARG TARGETOS TARGETARCH
RUN apt-get update \
 && apt-get install -y --no-install-recommends libssl3 ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/server /server
# Fail the build when the program cannot load its shared libraries or glibc symbols on this base.
RUN <<'SCRIPT'
set -eu
program="/server/bin/${TARGETOS}-${TARGETARCH}/peppy-network-whatsapp"
# A failing ldd (for example "not a dynamic executable") must fail the build, with its diagnostic.
if ! out="$(ldd "$program" 2>&1)"; then
  printf '%s\n' "$out" >&2
  echo "ldd failed for peppy-network-whatsapp" >&2
  exit 1
fi
printf '%s\n' "$out"
# A missing library can also appear in ldd's successful output.
if printf '%s\n' "$out" | grep -q 'not found'; then
  echo "peppy-network-whatsapp has unresolved libraries" >&2
  exit 1
fi
SCRIPT

FROM scratch
COPY --from=check /server /server

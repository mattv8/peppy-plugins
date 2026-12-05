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

FROM golang:1.26 AS build
WORKDIR /work
COPY --from=peppy services/connector/bridge /work/peppy/services/connector/bridge
COPY . /work/companion
WORKDIR /work/companion/plugins/whatsapp/connector
RUN printf 'go 1.26.0\n\nuse (\n\t.\n\t/work/peppy/services/connector/bridge\n)\n' > go.work \
 && CGO_ENABLED=1 go build -trimpath -o /out/peppy-connector-bridge-whatsapp ./cmd/peppy-connector-bridge-whatsapp

FROM ${PEPPY_CONNECTOR_IMAGE}
COPY --from=build /out/peppy-connector-bridge-whatsapp /usr/local/bin/peppy-connector-bridge
# The binary is GPL-3.0-or-later and links the modules in THIRD_PARTY_NOTICES.md; ship their notices
# with it. The corresponding source is the companion repository at the image's build revision.
COPY --from=build /work/companion/plugins/whatsapp/LICENSE /usr/share/doc/peppy-connector-whatsapp/LICENSE
COPY --from=build /work/companion/plugins/whatsapp/THIRD_PARTY_NOTICES.md /usr/share/doc/peppy-connector-whatsapp/THIRD_PARTY_NOTICES.md

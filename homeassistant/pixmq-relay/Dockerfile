# The relay binary from its released image, on the Home Assistant base image
# (s6-overlay, bashio for the options). BUILD_VERSION is the app version from
# config.yaml, set by the Supervisor.
ARG BUILD_VERSION
FROM ghcr.io/schorsch3000/pixmq-relay:${BUILD_VERSION} AS relay

FROM ghcr.io/home-assistant/base:3.23
COPY --from=relay /pixmq-relay /usr/bin/pixmq-relay
COPY rootfs /

ARG BUILD_VERSION BUILD_ARCH
LABEL \
  io.hass.version="${BUILD_VERSION}" \
  io.hass.type="app" \
  io.hass.arch="${BUILD_ARCH}" \
  org.opencontainers.image.title="PixMQ Relay" \
  org.opencontainers.image.source="https://github.com/schorsch3000/PixMQ" \
  org.opencontainers.image.licenses="MIT"

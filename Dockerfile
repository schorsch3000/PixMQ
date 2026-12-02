# Images for pixmq-relay and pixmq-juggler: a static binary on scratch, plus
# CA certificates (the Juggler fetches https assets). The binaries need no
# libc (CGO_ENABLED=0); time zones are compiled into the Juggler.
#
#   docker build --target relay -t pixmq-relay .
#   docker build --target juggler -t pixmq-juggler .
#
# Cross builds (docker buildx --platform linux/arm64,...) compile natively on
# the build machine for the target architecture.

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir /data
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/ ./cmd/pixmq-relay ./cmd/pixmq-juggler

FROM scratch AS relay
COPY --from=build /out/pixmq-relay /pixmq-relay
# BlueZ of the host, mount its socket: -v /run/dbus/system_bus_socket:/run/dbus/system_bus_socket
ENV DBUS_SYSTEM_BUS_ADDRESS=unix:path=/run/dbus/system_bus_socket
USER 65534:65534
ENTRYPOINT ["/pixmq-relay"]

FROM scratch AS juggler
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/pixmq-juggler /pixmq-juggler
# uploaded images; a volume mounted here takes over the owner
COPY --from=build --chown=65534:65534 /data /data
ENV PIXMQ_DATA=/data PIXMQ_HTTP=:8080
EXPOSE 8080
USER 65534:65534
ENTRYPOINT ["/pixmq-juggler"]

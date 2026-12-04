# Static binaries for the machines PixMQ runs on. Results go to build/.
#
#   make              all programs for this machine
#   make test
#   make cross        check that everything builds for all release platforms
#   make release      release packages for all platforms in release/ (VERSION=v1.2.3)
#
# Release packages, one per program and platform:
#   pixmq-juggler-<version>-<os>-<arch>.tar.gz   (.zip for Windows)
#   pixmq-relay-<version>-<os>-<arch>.tar.gz
# The relay is not built for macOS: its Bluetooth library needs cgo there.

PROGRAMS = pixmq-relay pixmq-juggler
TOOLS    = pixctl
VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -s -w -X main.version=$(VERSION)

# os/arch[/arm version]
JUGGLER_PLATFORMS = linux/amd64 linux/arm64 linux/arm/7 linux/arm/6 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64
RELAY_PLATFORMS   = linux/amd64 linux/arm64 linux/arm/7 linux/arm/6 windows/amd64 windows/arm64

.PHONY: all test cross release clean

all:
	CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

test:
	go vet ./...
	go test ./...

# build <program> <platforms>: compile only
define build
	@for p in $(2); do \
		os=$${p%%/*}; rest=$${p#*/}; arch=$${rest%%/*}; arm=; \
		case $$rest in arm/*) arm=$${rest#arm/};; esac; \
		echo "$(1) $$p"; \
		GOOS=$$os GOARCH=$$arch GOARM=$$arm CGO_ENABLED=0 go build -o /dev/null ./cmd/$(1) || exit 1; \
	done
endef

cross:
	$(call build,pixmq-juggler,$(JUGGLER_PLATFORMS))
	$(call build,pixmq-relay,$(RELAY_PLATFORMS))

# package <program> <platforms> <extra files for Linux>
define package
	@for p in $(2); do \
		os=$${p%%/*}; rest=$${p#*/}; arch=$${rest%%/*}; arm=; \
		case $$rest in arm/*) arm=$${rest#arm/}; suffix=armv$$arm;; *) suffix=$$arch;; esac; \
		name=$(1)-$(VERSION)-$$os-$$suffix; dir=release/$$name; ext=; \
		[ $$os = windows ] && ext=.exe; \
		mkdir -p $$dir && \
		GOOS=$$os GOARCH=$$arch GOARM=$$arm CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $$dir/$(1)$$ext ./cmd/$(1) && \
		cp README.md LICENSE CHANGELOG.md $$dir/ && \
		if [ $$os = linux ]; then mkdir -p $$dir/deploy && cp $(3) $$dir/deploy/; fi && \
		if [ $$os = linux ] && [ $(1) = pixmq-relay ]; then \
			GOOS=$$os GOARCH=$$arch GOARM=$$arm CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $$dir/ $(addprefix ./tools/,$(TOOLS)); fi && \
		if [ $$os = windows ]; then (cd release && zip -qr $$name.zip $$name); \
		else tar -C release -czf release/$$name.tar.gz $$name; fi && \
		rm -r $$dir || exit 1; \
	done
endef

release:
	rm -rf release && mkdir -p release
	$(call package,pixmq-juggler,$(JUGGLER_PLATFORMS),deploy/pixmq-juggler.service deploy/pixmq.env deploy/mosquitto.conf)
	$(call package,pixmq-relay,$(RELAY_PLATFORMS),deploy/pixmq-relay.service deploy/pixmq.env)
	cd release && sha256sum *.tar.gz *.zip > SHA256SUMS

clean:
	rm -rf build release

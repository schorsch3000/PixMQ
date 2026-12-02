# Static binaries for the machines PixMQ runs on. Results go to build/.
#
#   make            all programs for this machine
#   make arm64      Raspberry Pi 3, 4, 5 with a 64 bit OS
#   make armv6      Raspberry Pi Zero, 1 (and 32 bit OS on newer models)
#   make test
#   make dist       release archives for all of them in dist/ (VERSION=v1.2.3)

PROGRAMS = pixmq-relay pixmq-juggler
TOOLS    = pixctl
VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -s -w -X main.version=$(VERSION)

ARCHES   = amd64 arm64 armv7 armv6

.PHONY: all amd64 arm64 armv7 armv6 test dist clean

all:
	CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

amd64 arm64:
	GOOS=linux GOARCH=$@ CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/linux-$@/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

armv6 armv7:
	GOOS=linux GOARCH=arm GOARM=$(subst armv,,$@) CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/linux-$@/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

# pixmq-<version>-linux-<arch>.tar.gz: the programs, deploy/, README.md
dist: $(ARCHES)
	rm -rf dist && mkdir -p dist
	for arch in $(ARCHES); do \
		name=pixmq-$(VERSION)-linux-$$arch; \
		mkdir -p dist/$$name && \
		cp build/linux-$$arch/* dist/$$name/ && \
		cp -r deploy README.md LICENSE CHANGELOG.md dist/$$name/ && \
		tar -C dist -czf dist/$$name.tar.gz $$name && \
		rm -r dist/$$name || exit 1; \
	done
	cd dist && sha256sum *.tar.gz > SHA256SUMS

test:
	go vet ./...
	go test ./...

clean:
	rm -rf build dist

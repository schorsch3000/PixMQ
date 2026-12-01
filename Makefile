# Static binaries for the machines PixMQ runs on. Results go to build/.
#
#   make            all programs for this machine
#   make arm64      Raspberry Pi 3, 4, 5 with a 64 bit OS
#   make armv6      Raspberry Pi Zero, 1 (and 32 bit OS on newer models)
#   make test

PROGRAMS = pixmq-relay pixmq-juggler
TOOLS    = pixctl
VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -s -w -X main.version=$(VERSION)

.PHONY: all amd64 arm64 armv6 test clean

all:
	CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

amd64 arm64:
	GOOS=linux GOARCH=$@ CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/linux-$@/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

armv6:
	GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' -o build/linux-armv6/ $(addprefix ./cmd/,$(PROGRAMS)) $(addprefix ./tools/,$(TOOLS))

test:
	go vet ./...
	go test ./...

clean:
	rm -rf build

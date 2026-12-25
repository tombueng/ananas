# ananas-chronik – build
#   make          static binary for ARCH (amd64) -> build/<arch>/ananas-chronik
#   make test     go vet + go test
#   make deb      Debian package for ARCH
#   make debs     packages for amd64, armhf and arm64 -> dist/
#   make clean
#
# Temporary files of go build/test go to build/tmp, not to /tmp.

VERSION := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' cmd/ananas-chronik/main.go)
ARCH    ?= amd64
GOARCH_amd64 := amd64
GOARCH_armhf := arm
GOARCH_arm64 := arm64
LDFLAGS := -s -w -X main.version=$(VERSION)
TMP     := $(CURDIR)/build/tmp
GOENV   := TMPDIR=$(TMP) GOTMPDIR=$(TMP)
BIN     := build/$(ARCH)/ananas-chronik

GO_SRC  := $(shell find cmd internal -name '*.go' -o -name '*.toml') go.mod go.sum

.PHONY: all binary test vet deb debs clean

all: binary

$(TMP):
	@mkdir -p $@

$(BIN): $(GO_SRC) | $(TMP)
	$(GOENV) CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH_$(ARCH)) GOARM=7 go build -trimpath -ldflags '$(LDFLAGS)' -o $@ ./cmd/ananas-chronik
	@ls -l $@

binary: $(BIN)

vet: | $(TMP)
	$(GOENV) go vet ./...

test: vet
	$(GOENV) go test ./...

deb: $(BIN)
	VERSION=$(VERSION) ARCH=$(ARCH) BIN=$(BIN) packaging/build-deb.sh

debs:
	$(MAKE) deb ARCH=amd64
	$(MAKE) deb ARCH=armhf
	$(MAKE) deb ARCH=arm64

clean:
	rm -rf build dist

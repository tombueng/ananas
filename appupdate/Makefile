# ananas-appupdate – Bauen / build
#   make          static binaries (amd64 and armhf) -> build/
#   make test     go vet + go test
#   make deb      Debian-Pakete                           -> dist/ananas-appupdate_<v>_{amd64,armhf}.deb
#   make clean
#
# Temporary files of go build/test go to build/tmp, not to /tmp.

VERSION := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' cmd/ananas-appupdate/main.go)
LDFLAGS := -s -w -X main.version=$(VERSION)
TMP     := $(CURDIR)/build/tmp
GOENV   := TMPDIR=$(TMP) GOTMPDIR=$(TMP) CGO_ENABLED=0
GO_SRC  := $(shell find cmd internal -name '*.go') go.mod go.sum

.PHONY: all test vet deb clean

all: build/ananas-appupdate-amd64 build/ananas-appupdate-armhf build/ananas-appupdate-arm64

$(TMP):
	@mkdir -p $@

build/ananas-appupdate-amd64: $(GO_SRC) | $(TMP)
	$(GOENV) GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '$(LDFLAGS)' -o $@ ./cmd/ananas-appupdate

build/ananas-appupdate-armhf: $(GO_SRC) | $(TMP)
	$(GOENV) GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags '$(LDFLAGS)' -o $@ ./cmd/ananas-appupdate

build/ananas-appupdate-arm64: $(GO_SRC) | $(TMP)
	$(GOENV) GOOS=linux GOARCH=arm64 go build -trimpath -ldflags '$(LDFLAGS)' -o $@ ./cmd/ananas-appupdate

vet: | $(TMP)
	$(GOENV) go vet ./...

test: vet
	$(GOENV) go test ./...

deb: all
	VERSION=$(VERSION) ARCH=amd64 packaging/build-deb.sh
	VERSION=$(VERSION) ARCH=armhf packaging/build-deb.sh
	VERSION=$(VERSION) ARCH=arm64 packaging/build-deb.sh

clean:
	rm -rf build dist

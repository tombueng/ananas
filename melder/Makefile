# nasmelder – Bauen / build
#   make          static binary                  -> build/nasmelder
#   make test     go vet + go test
#   make deb      Debian-Paket                    -> dist/nasmelder_<v>_amd64.deb
#   make demo     "nasmelder check" mit den Testdaten
#   make mem      measure the memory use of "nasmelder check" with the test data
#   make clean
#
# Temporary files of go build/test go to build/tmp, not to /tmp.

VERSION := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' cmd/nasmelder/main.go)
GOOS    ?= linux
GOARCH  ?= amd64
LDFLAGS := -s -w -X main.version=$(VERSION)
GOFLAGS := -trimpath
TMP     := $(CURDIR)/build/tmp
GOENV   := TMPDIR=$(TMP) GOTMPDIR=$(TMP)

GO_SRC  := $(shell find cmd internal -name '*.go' -o -name '*.toml') go.mod go.sum

.PHONY: debs deb-armhf deb-arm64 all binary test vet deb demo mem clean

all: binary

$(TMP):
	@mkdir -p $@

build/nasmelder: $(GO_SRC) | $(TMP)
	$(GOENV) CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $@ ./cmd/nasmelder
	@ls -l $@

binary: build/nasmelder

vet: | $(TMP)
	$(GOENV) go vet ./...

test: vet
	$(GOENV) go test ./...

deb: build/nasmelder
	VERSION=$(VERSION) ARCH=$(GOARCH) BIN=build/nasmelder packaging/build-deb.sh

demo: build/nasmelder
	./build/nasmelder --config testdata/config.toml check --testdata testdata; true

mem: build/nasmelder
	@/usr/bin/time -f 'Peak memory (RSS): %M KiB, run time %e s' \
		./build/nasmelder --config testdata/config.toml check --testdata testdata >/dev/null; true

# packages for all architectures -> dist/ ; armhf and arm64 can also be built alone
debs: deb-armhf deb-arm64
	$(MAKE) -B build/nasmelder GOARCH=amd64
	VERSION=$(VERSION) ARCH=amd64 BIN=build/nasmelder packaging/build-deb.sh

deb-armhf: | $(TMP)
	$(GOENV) CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o build/nasmelder-armhf ./cmd/nasmelder
	VERSION=$(VERSION) ARCH=armhf BIN=build/nasmelder-armhf packaging/build-deb.sh

deb-arm64: | $(TMP)
	$(GOENV) CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o build/nasmelder-arm64 ./cmd/nasmelder
	VERSION=$(VERSION) ARCH=arm64 BIN=build/nasmelder-arm64 packaging/build-deb.sh

clean:
	rm -rf build dist

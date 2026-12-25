# nasportal – build
#   make          frontend (npm) + static Go binary  -> build/nasportal
#   make test     go vet + go test
#   make vulncheck govulncheck (network)
#   make deb      Debian package                      -> dist/nasportal_<v>_amd64.deb
#   make mock     run in mock mode (https://localhost:5001, admin/admin)
#   make clean

VERSION := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' cmd/nasportal/main.go)
GOOS    ?= linux
GOARCH  ?= amd64
LDFLAGS := -s -w -X main.version=$(VERSION)
GOFLAGS := -trimpath

WEB_SRC := $(shell find web/src web/index.html web/public web/vite.config.js docs/benutzerhandbuch -type f 2>/dev/null)
GO_SRC  := $(shell find cmd internal catalog web/embed.go -name '*.go' -o -name '*.toml' -o -name '*.yaml' 2>/dev/null) go.mod go.sum

.PHONY: debs deb-armhf deb-arm64 all frontend binary test vet vulncheck deb mock clean distclean size

all: binary

web/node_modules/.package-lock.json: web/package.json web/package-lock.json
	cd web && npm ci --no-audit --no-fund
	@touch $@

web/dist/index.html: web/node_modules/.package-lock.json $(WEB_SRC)
	cd web && npm run build

frontend: web/dist/index.html

build/nasportal: web/dist/index.html $(GO_SRC)
	@mkdir -p build
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $@ ./cmd/nasportal
	@ls -l $@

binary: build/nasportal

# go vet/test do not need the real frontend; an empty dist/ is enough.
web/dist/.placeholder:
	@mkdir -p web/dist && touch $@

vet: web/dist/.placeholder
	go vet ./...

test: vet
	go test ./...

# needs network (downloads govulncheck and the vulnerability database)
vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

deb: build/nasportal
	VERSION=$(VERSION) ARCH=$(GOARCH) BIN=build/nasportal packaging/build-deb.sh

mock: build/nasportal
	./build/nasportal --mock

size: web/dist/index.html
	@echo "frontend (gzip as delivered):"; \
	find web/dist -type f ! -name '*.gz' | while read f; do \
	  if [ -f "$$f.gz" ]; then stat -c %s "$$f.gz"; else stat -c %s "$$f"; fi; done | \
	  awk '{s+=$$1} END {printf "  %.1f KiB\n", s/1024}'

# packages for all architectures -> dist/ ; armhf and arm64 can also be built alone
debs: deb-armhf deb-arm64
	$(MAKE) -B build/nasportal GOARCH=amd64
	VERSION=$(VERSION) ARCH=amd64 BIN=build/nasportal packaging/build-deb.sh

deb-armhf: web/dist/index.html
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o build/nasportal-armhf ./cmd/nasportal
	VERSION=$(VERSION) ARCH=armhf BIN=build/nasportal-armhf packaging/build-deb.sh

deb-arm64: web/dist/index.html
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o build/nasportal-arm64 ./cmd/nasportal
	VERSION=$(VERSION) ARCH=arm64 BIN=build/nasportal-arm64 packaging/build-deb.sh

clean:
	rm -rf build dist web/dist
	@mkdir -p web/dist && touch web/dist/.placeholder

distclean: clean
	rm -rf web/node_modules mock-data

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
UPX ?= 0
APK ?= apk

LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)
FULL_TAGS := embedgzip
LITE_TAGS := lite,nethttpomithttp2,embedgzip
DIST := dist

.PHONY: web-assets test vet build build-lite build-all ipk apk packages clean

web-assets:
	go generate ./internal/web/static

test: web-assets
	go test -race -v ./...
	go test -tags "$(LITE_TAGS)" -v ./...
	go test -tags "$(FULL_TAGS)" -v ./internal/web/...
	go vet ./...
	go vet -tags "$(LITE_TAGS)" ./...

vet: web-assets
	go vet ./...
	go vet -tags "$(LITE_TAGS)" ./...

build: web-assets
	CGO_ENABLED=0 go build -tags "$(FULL_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o xdu-aircon ./cmd/xdu-aircon

build-lite: web-assets
	CGO_ENABLED=0 go build -tags "$(LITE_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o xdu-aircon-lite ./cmd/xdu-aircon

build-all: clean web-assets
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags "$(LITE_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-lite-linux-amd64 ./cmd/xdu-aircon
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags "$(LITE_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-lite-linux-arm64 ./cmd/xdu-aircon
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -tags "$(LITE_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-lite-linux-armv7 ./cmd/xdu-aircon
	CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build -tags "$(LITE_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-lite-linux-mipsle ./cmd/xdu-aircon
	CGO_ENABLED=0 GOOS=linux GOARCH=mips GOMIPS=softfloat go build -tags "$(LITE_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-lite-linux-mips ./cmd/xdu-aircon
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags "$(FULL_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-linux-amd64 ./cmd/xdu-aircon
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags "$(FULL_TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/xdu-aircon-linux-arm64 ./cmd/xdu-aircon
ifeq ($(UPX),1)
	@if command -v upx >/dev/null 2>&1; then \
		for f in $(DIST)/xdu-aircon*; do upx --best --lzma "$$f" || true; done; \
	else \
		echo "upx not found; skipping compression"; \
	fi
endif

ipk: build-all
	VERSION="$(VERSION)" bash deploy/openwrt/build-ipk.sh "$(DIST)"

apk: build-all
	APK="$(APK)" VERSION="$(VERSION)" bash deploy/openwrt/build-apk.sh "$(DIST)"

packages: build-all
	VERSION="$(VERSION)" bash deploy/openwrt/build-ipk.sh "$(DIST)"
	APK="$(APK)" VERSION="$(VERSION)" bash deploy/openwrt/build-apk.sh "$(DIST)"

clean:
	rm -rf $(DIST) internal/web/static/dist xdu-aircon xdu-aircon-lite

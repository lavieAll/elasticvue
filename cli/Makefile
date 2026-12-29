GO ?= go
GOFLAGS ?= -mod=mod
GOPROXY ?= https://goproxy.cn,direct
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PACKAGE := github.com/lavieAll/elasticvue/cli/internal/cli
LDFLAGS := -s -w -X $(PACKAGE).Version=$(VERSION) -X $(PACKAGE).Commit=$(COMMIT) -X $(PACKAGE).Date=$(DATE)

export GOFLAGS
export GOPROXY

.PHONY: build build-all linux-amd64 linux-arm64 test lint fmt pack clean install

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/esctl ./cmd/esctl

linux-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/esctl-linux-amd64 ./cmd/esctl

linux-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/esctl-linux-arm64 ./cmd/esctl

build-all: linux-amd64 linux-arm64

test:
	$(GO) test ./...

lint:
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed for:"; echo "$$unformatted"; exit 1; fi
	$(GO) vet ./...

fmt:
	gofmt -w .

pack: build-all
	@for arch in amd64 arm64; do \
		dir="dist/esctl-$(VERSION)-linux-$$arch"; \
		rm -rf "$$dir"; mkdir -p "$$dir"; \
		cp "dist/esctl-linux-$$arch" "$$dir/esctl"; \
		cp ../LICENSE "$$dir/LICENSE" 2>/dev/null || true; \
		cp packaging/install.sh "$$dir/install.sh"; \
		cp ../docs/cli/quickstart.md "$$dir/README.md" 2>/dev/null || true; \
		tar -C dist -czf "dist/esctl-$(VERSION)-linux-$$arch.tar.gz" "esctl-$(VERSION)-linux-$$arch"; \
	done

clean:
	rm -rf bin dist

install: build
	install -d /usr/local/bin
	install -m 0755 bin/esctl /usr/local/bin/esctl

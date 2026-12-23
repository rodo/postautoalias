.PHONY: build test vet fmt tidy clean version

BIN := bin/postautoalias

# Version metadata injected into the binary (overridable: `make build VERSION=1.2.3`).
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

# Word list embedded for alias.mode "word". Default: internal/wordlist/fr.txt.
# Use another one with `make build WORDS=path/to/list.txt` (one word per line,
# 3-6 lowercase ASCII letters); it is copied to internal/wordlist/custom.txt.
WORDS ?=
CUSTOM_WORDS := internal/wordlist/custom.txt
ifneq ($(WORDS),)
BUILD_TAGS := -tags customwords
endif

build:
ifneq ($(WORDS),)
	cp "$(WORDS)" $(CUSTOM_WORDS)
endif
	CGO_ENABLED=0 go build $(BUILD_TAGS) -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/postautoalias

version: build
	@$(BIN) --version

test:
	go test -race -count=1 ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

tidy:
	go mod tidy

clean:
	rm -rf bin $(CUSTOM_WORDS)

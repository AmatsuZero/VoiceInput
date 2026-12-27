MODULE := github.com/daubert/voiceinput/browser-bridge
BIN_NAME := voiceinput-bridge
DIST_DIR := dist
VERSION ?= 0.1.0-dev
LDFLAGS := -s -w -X $(MODULE)/internal/config.Version=$(VERSION)

GO_ENV := CGO_ENABLED=0 GOTELEMETRY=off

.PHONY: all build build-darwin build-windows build-linux test test-race clean verify-stage1 verify-all

all: build-darwin

build: build-darwin

build-darwin:
	@mkdir -p $(DIST_DIR)/darwin-arm64
	$(GO_ENV) GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/darwin-arm64/$(BIN_NAME) ./cmd/voiceinput-bridge

build-windows:
	@mkdir -p $(DIST_DIR)/windows-amd64 $(DIST_DIR)/windows-arm64
	$(GO_ENV) GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/windows-amd64/$(BIN_NAME).exe ./cmd/voiceinput-bridge
	$(GO_ENV) GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/windows-arm64/$(BIN_NAME).exe ./cmd/voiceinput-bridge

build-linux:
	@mkdir -p $(DIST_DIR)/linux-amd64
	$(GO_ENV) GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/linux-amd64/$(BIN_NAME) ./cmd/voiceinput-bridge

test:
	$(GO_ENV) go test -v ./...

test-race:
	GOTELEMETRY=off go test -race ./...

verify-stage1: test-race build-darwin build-windows
	@echo "Stage 1 verification passed (darwin/arm64 + windows/amd64 + windows/arm64, zero CGO)."

verify-all: test-race build-darwin build-windows
	@echo "All stages verified (race tests + darwin/arm64 + windows/amd64 + windows/arm64 zero-CGO binaries)."

clean:
	rm -rf $(DIST_DIR)

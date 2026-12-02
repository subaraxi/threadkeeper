BIN    := threadkeep
PREFIX := $(HOME)/.local/bin
DIST   := dist

.PHONY: all build install uninstall test audit release clean

all: build

build:
	go build -o $(BIN) ./cmd/threadkeep

install: build
	@mkdir -p $(PREFIX)
	ln -sfn $(CURDIR)/$(BIN) $(PREFIX)/$(BIN)
	@echo "linked $(PREFIX)/$(BIN) -> $(CURDIR)/$(BIN)"

uninstall:
	rm -f $(PREFIX)/$(BIN)

test: audit
	go vet ./...
	go test -count=1 ./...
	@test -z "$$(gofmt -l cmd)" || { echo "gofmt needed on:"; gofmt -l cmd; exit 1; }
	@echo "audit clean, vet clean, gofmt clean, tests passed"

audit:
	@bash scripts/audit.sh

release: test
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST)/$(BIN)-linux-amd64 ./cmd/threadkeep
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST)/$(BIN)-windows-amd64.exe ./cmd/threadkeep
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(DIST)/$(BIN)-darwin-arm64 ./cmd/threadkeep
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST)/$(BIN)-darwin-amd64 ./cmd/threadkeep
	@ls -lh $(DIST)

clean:
	rm -f $(BIN)
	rm -rf $(DIST)

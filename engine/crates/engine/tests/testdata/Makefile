GO ?= go
BIN := bin/server

.PHONY: all test clean

all: $(BIN)

$(BIN): $(wildcard *.go)
	$(GO) build -o $@ ./cmd/server

test:
	$(GO) test ./...

clean:
	rm -rf bin

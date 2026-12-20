BIN := bin/agentphone
GO  ?= go

.PHONY: all build test vet fmt lint run doctor browsers clean

all: fmt vet test build

build:
	$(GO) build -trimpath -o $(BIN) ./cmd/agentphone

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

# Runs the flow against accounts.txt.
run: build
	./$(BIN) run

# Validates config, API key, and account file; creates and stops one probe browser.
doctor: build
	./$(BIN) doctor

browsers: build
	./$(BIN) browsers

clean:
	rm -rf bin out

BINARY := gigaproxy
PKG := ./...

.PHONY: all build test vet fmt run clean install-electron

all: fmt vet test build

build:
	go build -trimpath -o $(BINARY) ./cmd/gigafree

# Install the pinned Electron runtime for the optional gateway transport.
install-electron:
	npm ci --include=dev --prefix tools/electron

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

run:
	go run ./cmd/gigafree

clean:
	rm -f $(BINARY)

VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test lint fmt

# Binaire statique pour la machine courante (CGO_ENABLED=0 : aucune dépendance à la libc).
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o tack ./cmd/tack

test:
	go test -race -count=1 ./...

lint:
	go vet ./...
	golangci-lint run

fmt:
	gofmt -w .

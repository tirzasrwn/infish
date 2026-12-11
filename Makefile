.PHONY: build test fmt lint

build:
	go build -o bin/infish ./cmd/infish

test:
	go test ./...

fmt:
	gofmt -l -w .

lint:
	go vet ./...

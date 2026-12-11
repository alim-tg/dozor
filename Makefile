VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS = -s -w -X main.version=$(VERSION)

.PHONY: build test vet demo linux docker

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/dozor ./cmd/dozor

test:
	go test ./...

vet:
	go vet ./...

demo: build
	./bin/dozor demo

linux:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/dozor-linux-amd64 ./cmd/dozor
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/dozor-linux-arm64 ./cmd/dozor

docker:
	docker build --build-arg VERSION=$(VERSION) -t dozor:$(VERSION) .

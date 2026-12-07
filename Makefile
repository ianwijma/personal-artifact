GO_IMAGE ?= golang:1.26-alpine
VERSION ?= dev
PKG ?= ./...

GO = docker run --rm -u $(shell id -u):$(shell id -g) \
	-e HOME=/tmp -e GOCACHE=/gocache -e GOMODCACHE=/gomod -e CGO_ENABLED=0 \
	-v $(CURDIR):/src -v pa-gomod:/gomod -v pa-gocache:/gocache -w /src $(GO_IMAGE) go

.PHONY: build test lint image tidy fmt

build:
	$(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/pa ./cmd/pa

test:
	$(GO) test $(PKG)

lint:
	@out=$$(docker run --rm -v $(CURDIR):/src -w /src $(GO_IMAGE) gofmt -l .); \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...

image:
	docker build -t personal-artifacts:$(VERSION) --build-arg VERSION=$(VERSION) .

tidy:
	$(GO) mod tidy

fmt:
	docker run --rm -u $(shell id -u):$(shell id -g) -v $(CURDIR):/src -w /src $(GO_IMAGE) gofmt -w .

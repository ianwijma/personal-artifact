GO_IMAGE ?= golang:1.26-alpine
VERSION ?= dev
PKG ?= ./...

GO = docker run --rm -u $(shell id -u):$(shell id -g) \
	-e HOME=/tmp -e GOCACHE=/gocache -e GOMODCACHE=/gomod -e CGO_ENABLED=0 \
	-v $(CURDIR):/src -v pa-gomod:/gomod -v pa-gocache:/gocache -w /src $(GO_IMAGE) go

.PHONY: build test lint image image-size helm-check tidy fmt

CHART = deploy/helm/personal-artifacts
HELM = docker run --rm -v $(CURDIR):/src -w /src --entrypoint helm alpine/helm:3.16.3
KUBECONFORM = docker run --rm -i ghcr.io/yannh/kubeconform:latest-alpine -strict -ignore-missing-schemas -summary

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

# fail line is temporary (60 MB), see Q3 in docs/open-questions.md
image-size:
	@b=$$(docker image inspect personal-artifacts:$(VERSION) --format '{{.Size}}'); mb=$$((b/1000000)); \
	echo "image size: $$mb MB"; \
	if [ $$mb -gt 60 ]; then echo "FAIL: above 60 MB"; exit 1; fi; \
	if [ $$mb -gt 30 ]; then echo "WARN: above 30 MB"; fi

helm-check:
	$(HELM) lint $(CHART) -f $(CHART)/ci/default-values.yaml
	$(HELM) lint $(CHART) -f $(CHART)/ci/s3-values.yaml
	$(HELM) template pa $(CHART) -f $(CHART)/ci/default-values.yaml | $(KUBECONFORM)
	$(HELM) template pa $(CHART) -f $(CHART)/ci/s3-values.yaml | $(KUBECONFORM)

tidy:
	$(GO) mod tidy

fmt:
	docker run --rm -u $(shell id -u):$(shell id -g) -v $(CURDIR):/src -w /src $(GO_IMAGE) gofmt -w .

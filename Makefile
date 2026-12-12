.PHONY: build test lint tidy run scan corpus stubconvert e2e e2e-ui e2e-real smoke

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/gosopds ./cmd/gosopds

test:
	go test ./...

tidy:
	go mod tidy

run: build
	./bin/gosopds serve

scan: build
	./bin/gosopds scan

lint:
	gofmt -l ./cmd ./internal ./tools
	go vet ./...

corpus:
	go build -trimpath -o bin/gencorpus ./tools/gencorpus

stubconvert:
	go build -trimpath -o bin/stubconvert ./tools/stubconvert

e2e:
	docker build -f Dockerfile.e2e -t gosopds:e2e .
	docker run --rm gosopds:e2e

e2e-ui:
	docker build -f Dockerfile.e2e-ui -t gosopds:e2e-ui .
	docker run --rm gosopds:e2e-ui

e2e-real:
	./scripts/e2e-real.sh

smoke:
	./scripts/smoke-prod.sh
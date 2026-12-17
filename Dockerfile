# Pre-baked deps image (Dockerfile.deps, built by the CI deps job);
# falls back to the plain golang base locally and in the GitHub mirror.
ARG DEPS_IMAGE=golang:1.27-alpine

FROM node:26-alpine AS spa
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN npm ci --prefix web
COPY web/ ./web/
RUN npm run build --prefix web

FROM ${DEPS_IMAGE} AS build
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/fb2cng/go.mod ./third_party/fb2cng/
RUN go mod download
COPY . .
COPY --from=spa /src/internal/web/dist ./internal/web/dist
ARG VERSION=dev
# Requires BuildKit (DOCKER_BUILDKIT=1 / buildx); the cache mount keeps
# GOCACHE warm across builds on the same daemon.
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X gosopds/internal/version.Value=${VERSION#v}" -o /gosopds ./cmd/gosopds

FROM alpine:3.25
RUN apk add --no-cache bash
COPY --from=build /gosopds /gosopds
ENTRYPOINT ["/gosopds"]
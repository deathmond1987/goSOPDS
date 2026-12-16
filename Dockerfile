FROM node:26-alpine AS spa
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN npm ci --prefix web
COPY web/ ./web/
RUN npm run build --prefix web

FROM golang:1.27-alpine AS build
ARG VERSION=dev
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/fb2cng/go.mod ./third_party/fb2cng/
RUN go mod download
COPY . .
COPY --from=spa /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X gosopds/internal/version.Value=${VERSION#v}" -o /gosopds ./cmd/gosopds

FROM alpine:3.25
RUN apk add --no-cache bash
COPY --from=build /gosopds /gosopds
ENTRYPOINT ["/gosopds"]
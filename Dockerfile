FROM node:26-alpine AS spa
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN npm ci --prefix web
COPY web/ ./web/
RUN npm run build --prefix web

FROM golang:1.27-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=spa /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X gosopds/internal/version.Value=${VERSION#v}" -o /gosopds ./cmd/gosopds

FROM alpine:3.25 AS converters
ARG FB2C_AMD64=https://github.com/rupor-github/fb2converter/releases/download/v1.78.5/fb2c-linux-amd64.zip
ARG FB2C_ARM64=https://github.com/rupor-github/fb2converter/releases/download/v1.78.5/fb2c-linux-arm64.zip
RUN apk add --no-cache curl unzip bash \
 && case "$(uname -m)" in \
      aarch64|arm64) FB2C_URL=${FB2C_ARM64} ;; \
      x86_64|amd64) FB2C_URL=${FB2C_AMD64} ;; \
      *) echo "unsupported architecture: $(uname -m)" && exit 1 ;; \
    esac \
 && mkdir -p /opt/convert/fb2c \
 && curl -fsSL -o /tmp/fb2c.zip "${FB2C_URL}" \
 && unzip -q /tmp/fb2c.zip -d /opt/convert/fb2c/ \
 && rm /tmp/fb2c.zip \
 && /opt/convert/fb2c/fb2c export /opt/convert/fb2c/
COPY docker/fb2conv /opt/convert/fb2c/fb2conv
RUN chmod +x /opt/convert/fb2c/fb2conv \
 && ln -sT fb2conv /opt/convert/fb2c/fb2epub \
 && ln -sT fb2conv /opt/convert/fb2c/fb2mobi

FROM alpine:3.25
RUN apk add --no-cache bash
COPY --from=build /gosopds /gosopds
COPY --from=converters /opt/convert/fb2c /opt/convert/fb2c
ENV GOSOPDS_FB2TOEPUB=/opt/convert/fb2c/fb2epub \
    GOSOPDS_FB2TOMOBI=/opt/convert/fb2c/fb2mobi
ENTRYPOINT ["/gosopds"]
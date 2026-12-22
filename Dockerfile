# Build stage for pure-Go backend (zero Node.js dependency)
FROM golang:1.26-alpine AS go-builder
ARG VERSION=0.2.0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.Version=${VERSION}" -o /out/tsubasa-manager ./cmd/manager

# Minimal runtime image (no Yamabiko binary bundled due to PolyForm Noncommercial license)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
RUN addgroup -S tsubasa && adduser -S -G tsubasa tsubasa
WORKDIR /app
COPY --from=go-builder /out/tsubasa-manager /usr/local/bin/tsubasa-manager
RUN mkdir -p /data && chown -R tsubasa:tsubasa /data
USER tsubasa
VOLUME ["/data"]
# Default ports: Controller API (18080), Subscription server (18081).
# Proxy gateway ports (default 21000-21999) are published via docker-compose / -p as needed.
EXPOSE 18080 18081
# Auto-discovers /data/config.yaml; pass flags (e.g. -config, -api-listen, -sub-listen) to override.
ENTRYPOINT ["/usr/local/bin/tsubasa-manager", "-data", "/data"]

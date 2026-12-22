# Build stage for Vue 3 frontend
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci || npm install
COPY web/ ./
RUN npm run build

# Build stage for Go backend
FROM golang:1.26-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/internal/webembed/dist ./internal/webembed/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tsubasa-manager ./cmd/manager

# Minimal runtime image (no Yamabiko binary bundled due to PolyForm Noncommercial license)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
RUN addgroup -S tsubasa && adduser -S -G tsubasa tsubasa
WORKDIR /app
COPY --from=go-builder /out/tsubasa-manager /usr/local/bin/tsubasa-manager
RUN mkdir -p /data && chown -R tsubasa:tsubasa /data
USER tsubasa
VOLUME ["/data"]
EXPOSE 18080 18081
ENTRYPOINT ["/usr/local/bin/tsubasa-manager", "-data", "/data", "-no-browser"]
CMD ["-web", "0.0.0.0:18080", "-sub", "0.0.0.0:18081"]

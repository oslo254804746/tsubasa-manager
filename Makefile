.PHONY: web build build-all test clean

VERSION ?= 0.1.0
LDFLAGS := -s -w -X main.Version=$(VERSION)

web:
	cd web && npm run build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager ./cmd/manager

build-all: web
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-linux-amd64 ./cmd/manager
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-linux-arm64 ./cmd/manager
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-windows-amd64.exe ./cmd/manager
	cd dist && sha256sum tsubasa-manager-* > SHA256SUMS.txt

test:
	go test -race -v ./...

clean:
	rm -rf dist web/dist internal/webembed/dist/*

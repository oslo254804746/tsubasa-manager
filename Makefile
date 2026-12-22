.PHONY: build build-all dashboard test clean

VERSION ?= 0.2.0
LDFLAGS := -s -w -X main.Version=$(VERSION)

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager ./cmd/manager

build-all:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-linux-amd64 ./cmd/manager
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-linux-arm64 ./cmd/manager
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-windows-amd64.exe ./cmd/manager
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-darwin-amd64 ./cmd/manager
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tsubasa-manager-darwin-arm64 ./cmd/manager
	cd dist && sha256sum tsubasa-manager-linux-amd64 tsubasa-manager-linux-arm64 tsubasa-manager-windows-amd64.exe tsubasa-manager-darwin-amd64 tsubasa-manager-darwin-arm64 > SHA256SUMS.txt

dashboard:
	@if [ -d dashboard/node_modules ]; then \
		cd dashboard && npm run build && SKIP_BUILD=1 bash ../scripts/build-dashboard.sh; \
	else \
		bash scripts/build-dashboard.sh; \
	fi

test:
	go test -race -v ./...

clean:
	rm -rf dist dashboard/dist

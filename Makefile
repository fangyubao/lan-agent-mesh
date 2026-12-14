.PHONY: test test-race vet verify build-linux build-windows build-mcp clean

test:
	cd daemon && go test ./...

test-race:
	cd daemon && go test -race ./...

vet:
	cd daemon && go vet ./...

verify: test test-race vet

build-mcp:
	cd mcp && npm ci && npm run build

build-linux:
	mkdir -p dist
	cd daemon && GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../dist/mesh-daemon-linux-amd64 ./cmd/mesh-daemon

build-windows:
	mkdir -p dist
	cd daemon && GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../dist/mesh-daemon-windows-amd64.exe ./cmd/mesh-daemon

clean:
	rm -rf dist mcp/dist mcp/node_modules

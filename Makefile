.PHONY: build build-surface test lint fmt vuln check

build:
	go build -o bin/deskpadd ./cmd/deskpadd

build-surface:
	go build -o bin/deskpad-surface ./cmd/deskpad-surface

test:
	go test -race ./...

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# Everything CI runs, except that the D-Bus tests skip without a session bus.
check: build build-surface test lint vuln
	./scripts/check-tracked-files.sh
	go mod tidy -diff
	cd housepb && go mod tidy -diff && go build ./...
	go vet ./...

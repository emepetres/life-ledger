# Life Ledger — single static binary, no external services.
# Build with cgo disabled so the result is a fully-static binary (ADR 0003).

BINARY := life-ledger
PKG    := ./cmd/life-ledger
export CGO_ENABLED = 0

IMAGE := life-ledger

.PHONY: run build check fmt-check test vet fmt clean test-backup hash-password docker-build

## run: start the server locally (one command, no external services).
run:
	go run $(PKG)

## hash-password: generate a bcrypt hash to paste into LIFELEDGER_PASSWORD_HASH.
hash-password:
	@go run ./cmd/hashpw

## build: compile the static binary into ./bin.
build:
	go build -o bin/$(BINARY) $(PKG)

## docker-build: build the production container image (same artifact CD ships).
docker-build:
	docker build -t $(IMAGE):local .

## check: everything a change must pass; CI and the software factory run it too.
check: fmt-check vet test

## fmt-check: fail if any Go source is not gofmt-clean.
fmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "These files are not gofmt-clean (fix with 'make fmt'):"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

## test: run the full test suite.
test:
	go test ./...

## test-backup: test the nightly backup script (needs age, rclone and sqlite3).
test-backup:
	bash deploy/minipc/test/backup_test.sh

## vet: static analysis.
vet:
	go vet ./...

## fmt: format all Go sources.
fmt:
	go fmt ./...

## clean: remove build artifacts.
clean:
	go clean
	rm -rf bin

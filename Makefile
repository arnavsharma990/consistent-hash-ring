.PHONY: all fmt fmt-check vet lint test race fuzz bench cover build run docker clean

all: fmt vet test

fmt:
	gofmt -w .

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "unformatted files:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

lint: vet fmt-check
	node --check web/app.js

test:
	go test ./...

race:
	go test -race ./...

fuzz:
	go test -fuzz=FuzzRing -fuzztime=10s .
	go test -fuzz=FuzzSnapshot -fuzztime=10s .
	go test -fuzz=FuzzBoundedRing -fuzztime=10s .

bench:
	go test -run '^$$' -bench . -benchmem .

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out

build:
	mkdir -p bin
	go build -trimpath -o bin/ringd ./cmd/ringd
	go build -trimpath -o bin/ringctl ./cmd/ringctl

run:
	go run ./cmd/ringd -addr :8080

docker:
	docker build -t ringmesh:dev .

clean:
	rm -rf bin coverage.out

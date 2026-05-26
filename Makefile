.PHONY: test race vet bench

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

bench:
	go test -run '^$$' -bench . -benchmem

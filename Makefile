.PHONY: build test vet check fmt fmt-check install clean

build:
	mkdir -p bin
	CGO_ENABLED=1 go build -trimpath -o bin/fileclean ./cmd/fileclean

test:
	CGO_ENABLED=1 go test -race ./...

vet:
	CGO_ENABLED=1 go vet ./...

check: fmt-check test vet

fmt:
	gofmt -w cmd internal

fmt-check:
	@test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)

install:
	CGO_ENABLED=1 go install ./cmd/fileclean

clean:
	rm -rf bin

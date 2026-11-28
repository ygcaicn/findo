.PHONY: build test vet check fmt fmt-check install distribution-check package clean

VERSION ?=
LDFLAGS = $(if $(VERSION),-X findo/internal/app.version=$(VERSION))

build:
	mkdir -p bin
	CGO_ENABLED=1 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/findo ./cmd/findo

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
	CGO_ENABLED=1 go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/findo
	CGO_ENABLED=1 go run ./cmd/findo rule add https://raw.githubusercontent.com/ygcaicn/findo/main/rules/official.yaml --file rules/official.yaml --if-missing

distribution-check:
	sh -n install.sh scripts/package.sh
	python3 -m unittest discover -s scripts -p 'test_*.py'

package:
	./scripts/package.sh "$(VERSION)"

clean:
	rm -rf bin

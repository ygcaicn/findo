.PHONY: build test install clean

build:
	CGO_ENABLED=1 go build -trimpath -o fileclean .

test:
	go test -race ./...
	go vet ./...

install:
	CGO_ENABLED=1 go install .

clean:
	rm -f fileclean

PREFIX ?= /usr/local
DESTDIR ?=

.PHONY: all build test install clean

all: build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/nohitl ./cmd/nohitl

test:
	go test -race ./...

install: build
	install -Dm755 bin/nohitl $(DESTDIR)$(PREFIX)/bin/nohitl

clean:
	rm -rf bin coverage.out

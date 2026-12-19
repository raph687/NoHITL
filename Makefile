PREFIX ?= /usr/local
DESTDIR ?=
VERSION ?= 0.1.0
ARCH ?= $(shell dpkg --print-architecture 2>/dev/null || echo amd64)

.PHONY: all build test install deb clean

all: build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/nohitl ./cmd/nohitl

test:
	go test -race ./...

install: build
	install -Dm755 bin/nohitl $(DESTDIR)$(PREFIX)/bin/nohitl

deb:
	@set -eu; \
	stage="$$(mktemp -d)"; \
	trap 'rm -rf "$$stage"' EXIT; \
	chmod 0755 "$$stage"; \
	mkdir -p "$$stage/DEBIAN" "$$stage/usr/bin" dist; \
	chmod 0755 "$$stage/DEBIAN" "$$stage/usr" "$$stage/usr/bin"; \
	GOOS=linux GOARCH=$(ARCH) CGO_ENABLED=0 go build -trimpath \
		-ldflags="-s -w -X main.version=$(VERSION)" \
		-o "$$stage/usr/bin/nohitl" ./cmd/nohitl; \
	chmod 0755 "$$stage/usr/bin/nohitl"; \
	printf '%s\n' \
		"Package: nohitl" \
		"Version: $(VERSION)" \
		"Section: devel" \
		"Priority: optional" \
		"Architecture: $(ARCH)" \
		"Depends: tmux" \
		"Maintainer: raph687" \
		"Description: tmux permission supervisor for coding CLIs" \
		" Rule-based and AI-assisted command approval supervisor for terminal" \
		" coding agents running inside tmux sessions." \
		> "$$stage/DEBIAN/control"; \
	chmod 0644 "$$stage/DEBIAN/control"; \
	dpkg-deb --build --root-owner-group "$$stage" "dist/nohitl_$(VERSION)_$(ARCH).deb"

clean:
	rm -rf bin dist coverage.out

# exo-linux-<arch> runs inside chats' containers, for hooks and checks. See internal/app/sandbox.go.
ARCH := $(shell go env GOARCH)

APP_SOURCES := main.go $(shell find internal agent fields sandbox web \( -name '*.go' -o -name '*.swift' \) -not -path 'web/node_modules/*' -not -path 'web/dist/*')
UI_SOURCES := $(shell find web/src -type f)

all: exo exo-linux-$(ARCH)

exo: web/dist/app.js internal/app/allowlist.json internal/app/look.mjs sandbox/Containerfile $(APP_SOURCES)
	go build -o exo .

exo-linux-$(ARCH): web/dist/app.js internal/app/allowlist.json internal/app/look.mjs sandbox/Containerfile $(APP_SOURCES)
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) go build -o $@ .

web/dist/app.js: web/node_modules web/build.mjs $(UI_SOURCES)
	npm --prefix web run build

web/node_modules: web/package-lock.json
	npm --prefix web ci
	touch web/node_modules

.PHONY: all check
check: exo
	./exo check

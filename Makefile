# exo-linux-<arch> runs inside chats' containers, for hooks and checks. See sandbox.go.
ARCH := $(shell go env GOARCH)

all: exo exo-linux-$(ARCH)

exo: web/dist/app.js allowlist.json sandbox/Containerfile $(wildcard *.go)
	go build -o exo .

exo-linux-$(ARCH): web/dist/app.js allowlist.json sandbox/Containerfile $(wildcard *.go)
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) go build -o $@ .

web/dist/app.js: web/node_modules web/build.mjs $(wildcard web/src/*)
	npm --prefix web run build

web/node_modules: web/package-lock.json
	npm --prefix web ci
	touch web/node_modules

.PHONY: all check
check: exo
	./exo check

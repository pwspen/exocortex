exo: web/dist/app.js allowlist.json $(wildcard *.go)
	go build -o exo .

web/dist/app.js: web/node_modules web/build.mjs $(wildcard web/src/*)
	npm --prefix web run build

web/node_modules: web/package-lock.json
	npm --prefix web ci
	touch web/node_modules

.PHONY: check
check: exo
	./exo check

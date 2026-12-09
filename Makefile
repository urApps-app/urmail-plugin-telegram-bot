URMAILCTL ?= ../../urmail/bin/urmailctl
SIGNING_KEY ?= $(HOME)/.urmail/official-signing.key

WEB_SOURCES := $(shell find web/src -type f 2>/dev/null) \
	web/index.html web/package.json web/package-lock.json \
	web/tsconfig.json web/tsconfig.node.json web/vite.config.ts web/vite.plugin.config.ts
GO_SOURCES := $(shell find . -name '*.go' -not -path './web/*' 2>/dev/null) go.mod $(wildcard go.sum)

.PHONY: build-web build test pack clean

build-web: web/dist/index.html dist/index.mjs

web/dist/index.html dist/index.mjs: $(WEB_SOURCES)
	cd web && npm ci --no-audit --no-fund && npm run build

plugin.wasm: $(GO_SOURCES)
	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o $@ .

build: build-web plugin.wasm

test:
	go test ./...

pack: build
	@rm -rf dist/.stage
	@mkdir -p dist/.stage/static dist/.stage/dist
	cp manifest.json plugin.wasm dist/.stage/
	cp dist/index.mjs dist/.stage/dist/index.mjs
	cp -R web/dist/. dist/.stage/static/
	@if [ -d ui ]; then cp -R ui dist/.stage/; fi
	@if [ -d i18n ]; then cp -R i18n dist/.stage/; fi
	$(URMAILCTL) plugin pack --dir dist/.stage --out dist/telegram-bot.urplug --key $(SIGNING_KEY)
	@rm -rf dist/.stage

clean:
	rm -rf dist plugin.wasm web/dist

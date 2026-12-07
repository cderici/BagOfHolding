.PHONY: web test-web test build icons dev e2e

# The bundles of the frontend test files, one per web/src/*.test.ts.
WEB_TESTS := $(patsubst web/src/%.ts,.webtest/%.mjs,$(wildcard web/src/*.test.ts))

# The page's script: web/src/main.ts bundled into web/dist/app.js, which
# the binary embeds.
web:
	go tool esbuild web/src/main.ts --bundle --minify --format=esm --target=es2020,safari15 --log-level=warning --outfile=web/dist/app.js

# The frontend type checks and unit tests. Node runs only these; esbuild
# bundles each test file for it.
test-web:
	npm ci --no-audit --no-fund
	npx tsc -p tsconfig.json
	npx tsc -p tsconfig.test.json
	mkdir -p .webtest
	for f in web/src/*.test.ts; do \
		go tool esbuild "$$f" --bundle --platform=node --format=esm --log-level=warning --outfile=".webtest/$$(basename "$$f" .ts).mjs" || exit 1; \
	done
	node --test $(WEB_TESTS)

# Every check: the bundle, the frontend tests, go vet, then the Go tests
# with the race detector, next to a throwaway Postgres that
# scripts/with-postgres.sh starts and removes.
test: web test-web
	go vet ./...
	./scripts/with-postgres.sh go test -race ./...

build: web
	go build -o depot ./cmd/depot

# The app icons, drawn from web/favicon.svg with ImageMagick. The maskable
# icon draws the logo inside the circle of 40 % radius, which Android's
# masks always show, on a square of the background colour.
icons:
	convert -background none -density 2000 web/favicon.svg -resize 192x192 -depth 8 -strip web/icons/icon-192.png
	convert -background none -density 2000 web/favicon.svg -resize 512x512 -depth 8 -strip web/icons/icon-512.png
	convert -size 512x512 'xc:#0d1422' \( -background none -density 2000 web/favicon.svg -resize 264x264 \) \
		-gravity center -composite -depth 8 -strip web/icons/icon-maskable-512.png

# Depot on http://localhost:8080 with a throwaway Postgres and made-up
# items; see scripts/dev.sh.
dev: web
	./scripts/with-postgres.sh ./scripts/dev.sh

# The browser end-to-end test against the compose stack; needs Docker with
# the compose plugin and the network. Not part of "make test".
e2e:
	./e2e/run.sh

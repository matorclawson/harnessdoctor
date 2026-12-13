.PHONY: build web test demo
build:
	go build -mod=vendor -trimpath -o bin/harnessdoctor .
web:
	cd web && npm ci --ignore-scripts && npm run build
test:
	@if [ -n "$$ZEO_ROOT" ]; then scripts/guarded-go-tests.sh; else go test -race ./...; fi
demo: build
	bin/harnessdoctor -demo

.PHONY: start
start: web build
	./bin/harnessdoctor

.PHONY: census
census: build
	./bin/harnessdoctor census

.PHONY: rust
rust:
	cd rust && cargo fmt --check && cargo clippy --offline --locked --all-targets -- -D warnings
	@if [ -n "$$ZEO_ROOT" ]; then cd rust && ../scripts/guarded-rust-tests.sh; else cd rust && cargo test --offline --locked; fi

.PHONY: verify
verify:
	$(MAKE) rust
	@out=$$(gofmt -l *.go) || { echo 'gofmt did not run'; exit 1; }; test -z "$$out" || { echo 'Run gofmt on Go source'; exit 1; }
	go vet ./...
	$(MAKE) test
	$(MAKE) build
	node scripts/web-dependencies.mjs check
	@if [ -n "$$ZEO_ROOT" ]; then scripts/guarded-node-tests.sh; else node --test web/app/*.test.ts; fi
	$(MAKE) web

.PHONY: build web test demo
build:
	go build -mod=vendor -trimpath -o bin/harnessdoctor .
web:
	cd web && npm ci --ignore-scripts && npm run build
test:
	go test -race ./...
	sh tests/upgrade-apply-test.sh
	sh tests/release-signature-test.sh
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
	cd rust && cargo fmt --check && cargo clippy --offline --locked --all-targets -- -D warnings && cargo test --offline --locked

.PHONY: verify
verify:
	$(MAKE) rust
	@out=$$(gofmt -l *.go) || { echo 'gofmt did not run'; exit 1; }; test -z "$$out" || { echo 'Run gofmt on Go source'; exit 1; }
	go vet ./...
	go test -race ./...
	sh tests/upgrade-apply-test.sh
	sh tests/release-signature-test.sh
	$(MAKE) build
	node scripts/web-dependencies.mjs check
	node scripts/check-zeo-tokens.mjs . --ui-dir web/app
	node --test web/app/*.test.ts
	$(MAKE) web

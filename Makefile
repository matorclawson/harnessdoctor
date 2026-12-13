ifneq ($(strip $(HD_GATE_SOURCE)),)
ifeq ($(strip $(ZEO_ROOT)),)
$(error ZEO_ROOT is required in snapshot mode)
endif
endif

GUARD_BUILD = $(if $(HD_GATE_SOURCE),scripts/guarded-build-command.sh,)
GUARD_CHILD = $(if $(HD_GATE_SOURCE),../scripts/guarded-build-command.sh,)

.PHONY: build web test demo
build:
	$(GUARD_BUILD) go build -mod=vendor -trimpath -o bin/harnessdoctor .
web:
	cd web && $(GUARD_CHILD) npm ci --ignore-scripts && $(GUARD_CHILD) npm run build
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
	cd rust && $(GUARD_CHILD) cargo fmt --check && $(GUARD_CHILD) cargo clippy --offline --locked --all-targets -- -D warnings
	@if [ -n "$$ZEO_ROOT" ]; then cd rust && ../scripts/guarded-rust-tests.sh; else cd rust && cargo test --offline --locked; fi

.PHONY: verify
verify:
	$(MAKE) rust
	@out=$$($(GUARD_BUILD) gofmt -l *.go) || { echo 'gofmt did not run'; exit 1; }; test -z "$$out" || { echo 'Run gofmt on Go source'; exit 1; }
	$(GUARD_BUILD) go vet ./...
	$(MAKE) test
	$(MAKE) build
	$(GUARD_BUILD) node scripts/web-dependencies.mjs check
	@if [ -n "$$ZEO_ROOT" ]; then scripts/guarded-node-tests.sh; else node --test web/app/*.test.ts; fi
	$(MAKE) web

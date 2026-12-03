.PHONY: build web test demo
build:
	go build -mod=vendor -trimpath -o bin/harnessdoctor .
web:
	cd web && npm ci --ignore-scripts && npm run build
test:
	go test -race ./...
demo: build
	bin/harnessdoctor -demo

.PHONY: start
start: web build
	./bin/harnessdoctor

.PHONY: census
census: build
	./bin/harnessdoctor census

.PHONY: verify
verify:
	@test -z "$$(gofmt -l *.go)" || { echo 'Run gofmt on Go source'; exit 1; }
	go vet ./...
	go test -race ./...
	$(MAKE) build
	node scripts/web-dependencies.mjs check
	$(MAKE) web

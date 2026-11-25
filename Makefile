.PHONY: build web test demo
build:
	go build -mod=vendor -trimpath -o bin/harnessdoctor .
web:
	cd web && npm ci && npm run build
test:
	go test -race ./...
demo: build
	bin/harnessdoctor -demo

.PHONY: start
start: web build
	./bin/harnessdoctor

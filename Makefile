.PHONY: default docs run run-with-docs build cross-build test lint clean check docker-build

TAG ?= latest

default:
	$(MAKE) run

docs:
	go run github.com/swaggo/swag/cmd/swag@v1.16.6 init

run:
	go run main.go

run-with-docs: docs
	go run main.go

build:
	mkdir -p ./tmp
	@version=dev; \
	if [ -z "$$(git status --porcelain 2>/dev/null)" ]; then \
		version=$$(git describe --exact-match --tags --match 'v[0-9]*' 2>/dev/null) || version=dev; \
	fi; \
	commit=$$(git rev-parse --verify HEAD 2>/dev/null) || commit=; \
	CGO_ENABLED=0 go build -ldflags="-X github.com/jusoaresg/gorgon/views.version=$$version -X github.com/jusoaresg/gorgon/views.commit=$$commit" -o ./tmp/main .

cross-build:
	set -e; \
	mkdir -p ./tmp; \
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ./tmp/main_linux_amd64 .; \
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o ./tmp/main_windows_amd64.exe .; \
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o ./tmp/main_darwin_arm64 .


test: 
	go test ./...

lint:
	go vet ./...

clean:
	rm -rf ./tmp
	rm -rf ./configs
	rm -rf ./downloads

check: test lint

docker-build:
	docker build -t jusoares/gorgon:$(TAG) .

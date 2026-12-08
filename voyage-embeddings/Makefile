PLUGIN := voyage-embeddings
VERSION ?= 0.1.0
GOOS := $(shell go env GOOS)
GOARCH := $(shell go env GOARCH)
LIB_EXT := $(if $(filter windows,$(GOOS)),dll,$(if $(filter darwin,$(GOOS)),dylib,so))
LIBRARY := $(PLUGIN).$(LIB_EXT)
ARCHIVE := $(PLUGIN)_$(VERSION)_$(GOOS)_$(GOARCH).zip

.PHONY: build test package

build:
	mkdir -p dist
	CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -ldflags '-s -w -X main.version=$(VERSION)' -o dist/$(LIBRARY) .

test:
	go test ./...

package: build
	cd dist && python3 -m zipfile -c $(ARCHIVE) $(LIBRARY)
	cd dist && sha256sum $(ARCHIVE) > checksums.txt

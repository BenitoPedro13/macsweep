VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: test build install dist clean

test:
	go vet ./...
	go test ./...

build:
	go build -ldflags "$(LDFLAGS)" -o macsweep ./cmd/macsweep

install:
	go install -ldflags "$(LDFLAGS)" ./cmd/macsweep

# make dist VERSION=v0.1.0 -> dist/macsweep_darwin_{arm64,amd64}.tar.gz + checksums
dist: clean
	mkdir -p dist
	for arch in arm64 amd64; do \
		GOOS=darwin GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/macsweep ./cmd/macsweep && \
		tar -C dist -czf dist/macsweep_darwin_$$arch.tar.gz macsweep && rm dist/macsweep; \
	done
	cd dist && shasum -a 256 *.tar.gz > checksums.txt

clean:
	rm -rf dist macsweep

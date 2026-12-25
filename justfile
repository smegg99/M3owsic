# justfile
app_name := "m3owsic"

# List available commands.
default:
    @just --list

# Run every repository check.
check: fmt-check lint vet test build check-cue check-locales check-version

# Format Go and CUE sources in place.
fmt:
    golangci-lint fmt
    go tool cue fmt ./internal/config ./i18n

# Fail when a source is not formatted, without rewriting it.
fmt-check:
    golangci-lint fmt --diff
    go tool cue fmt --check ./internal/config ./i18n

# Run the linters.
lint:
    golangci-lint run ./...

# Run go vet.
vet:
    go vet ./...

# Run all tests.
test:
    go test ./...

# Build the binary into bin/.
build:
    mkdir -p bin
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/{{app_name}} ./cmd/m3owsic

# Pack the checked Linux binary into release/VERSION.
release: check
    #!/usr/bin/env bash
    set -euo pipefail
    version="$(cat VERSION)"
    out="release/${version}"
    archive="{{app_name}}-${version}-linux-amd64.tar.gz"
    rm -rf "$out"
    mkdir -p "$out"
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$out/{{app_name}}" ./cmd/m3owsic
    tar -C "$out" --owner=0 --group=0 -czf "$out/$archive" {{app_name}} -C "{{justfile_directory()}}" LICENSE
    rm "$out/{{app_name}}"
    (cd "$out" && sha256sum "$archive" > SHA256SUMS)
    echo "$out"

# Install the binary for the current user.
install: build
    install -Dm 0755 bin/{{app_name}} "$HOME/.local/bin/{{app_name}}"

# Regenerate the Go types from the CUE config schema.
gen-types:
    cd internal/config && go tool cue exp gengotypes . && gofmt -s -w cue_types_*_gen.go

# Rebuild the locale bundle from its sources.
locales:
    go tool loc build -c i18n/config.cue

# Fail when the committed locale bundle differs from its sources.
check-locales:
    go tool loc check -c i18n/config.cue

# Fail when the committed config types differ from the schema.
check-cue:
    #!/usr/bin/env bash
    set -euo pipefail
    root="{{justfile_directory()}}"
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    go build -o "$tmp/cue" cuelang.org/go/cmd/cue
    mkdir "$tmp/config"
    cp "$root/internal/config/schema.cue" "$tmp/config/"
    (cd "$tmp/config" && "$tmp/cue" exp gengotypes . >/dev/null && gofmt -s -w cue_types_*_gen.go)
    for generated in "$tmp"/config/cue_types_*_gen.go; do
        diff -u "$root/internal/config/$(basename "$generated")" "$generated"
    done

# Fail when VERSION is malformed.
check-version:
    @grep -qxE '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)' VERSION

# Remove generated output.
clean:
    rm -rf bin release

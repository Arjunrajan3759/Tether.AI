GO ?= go
NPM ?= npm
.DEFAULT_GOAL := build
export CGO_ENABLED := 0

.PHONY: frontend build build-all build-linux build-darwin build-windows run desktop test dev
frontend:
	$(NPM) --prefix web ci
	$(NPM) --prefix web run build

build: frontend
	$(GO) build -o tether.exe ./cmd/tether

# The Go helper sets child-process environment portably on Windows and Unix.
build-all: frontend
	$(GO) run ./scripts/build.go -go "$(GO)"

build-linux: frontend
	$(GO) run ./scripts/build.go -go "$(GO)" linux/amd64 linux/arm64

build-darwin: frontend
	$(GO) run ./scripts/build.go -go "$(GO)" darwin/amd64 darwin/arm64

build-windows: frontend
	$(GO) run ./scripts/build.go -go "$(GO)" windows/amd64 windows/arm64

run:
	$(GO) run ./cmd/tether

desktop:
	$(GO) run ./cmd/tether --desktop

test:
	$(GO) test ./...

# Run `npm --prefix web run dev` in another terminal for the live frontend.
dev:
	$(GO) run ./cmd/tether --dev

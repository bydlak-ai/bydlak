GO ?= go

.PHONY: build install engine web test vet lint run tidy generate generate-check release e2e-live e2e-fake

# Rebuild the embedded web UI. web/dist is committed (go:embed bakes it into the
# binary, and `go install @main` has no Node), so run this before committing any
# web/src change — CI's web-dist job fails if the committed bundle is stale.
web:
	cd web && npm ci && npm run build

build:
	$(GO) build ./...

# engine builds the code intelligence engine for this machine into the
# gitignored internal/codeintel/blob/, which `-tags codeintel` embeds (KTD2).
# It first fetches the pinned model weights the engine embeds (KTD3); that is
# a no-op once engine/models/ matches engine/models.lock.
engine:
	./scripts/fetch-models.sh
	GO=$(GO) ./scripts/build-engine.sh $$($(GO) env GOOS) $$($(GO) env GOARCH)

# install ships the embedded UI, so rebuild it first — the installed binary is
# only as fresh as web/dist. With cargo on PATH it also embeds the engine;
# without it the binary installs with code intelligence off.
install: web
	@if command -v cargo >/dev/null 2>&1; then \
		$(MAKE) engine && $(GO) install -tags codeintel ./cmd/bydlak; \
	else \
		echo "warning: cargo not found; installing without the code intelligence engine" >&2; \
		$(GO) install ./cmd/bydlak; \
	fi
	@echo "Installed to $$($(GO) env GOPATH)/bin/bydlak"
	@echo "Run bydlak and connect a model in Settings → Providers."

generate:
	$(GO) generate ./...

# generate-check regenerates and fails if anything changed — the ADR-0004
# guarantee that committed tool schemas match the arg structs.
generate-check: generate
	git diff --exit-code

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

lint:
	golangci-lint run

run:
	$(GO) run ./cmd/bydlak

# Cut a release: tag the next patch (or `make release VERSION=v0.2.0`) and push
# it. The release workflow builds and publishes the binaries on the tag — a
# tag push needs only write access, unlike `gh workflow run` (repo admin).
release:
	./scripts/release.sh $(VERSION)

# Broad end-to-end proof: static gate + fake zero-setup + live OpenRouter via doppler.
e2e-live:
	./scripts/e2e-live.sh

e2e-fake:
	./scripts/e2e-live.sh --fake-only

capability-audit:
	./scripts/capability-audit.sh

capability-audit-fake:
	./scripts/capability-audit.sh --fake-only

tidy:
	$(GO) mod tidy

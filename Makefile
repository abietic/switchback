GO ?= go
OPENSPEC ?= npx --yes @fission-ai/openspec@1.6.0
CODEGRAPH ?= codegraph

.PHONY: build run test unit integration race fmt fmt-check vet migration-check generated-protocol-check worker-image-check secret-scan publication-check publication-check-history python-check openspec-check verify codegraph-init codegraph-status codegraph-smoke real-provider-acceptance m2-real-provider-acceptance runtime-recovery-acceptance failure-acceptance local-env local-config local-up local-down clean

build:
	$(GO) build -o bin/switchback-backend ./cmd/switchback-backend

run:
	$(GO) run ./cmd/switchback-backend

test:
	$(GO) test ./...

unit:
	$(GO) test -short ./...

integration:
	$(GO) test -tags=integration ./...

race:
	$(GO) test -race ./...

fmt:
	find cmd internal test -type f -name '*.go' -exec gofmt -w {} +

fmt-check:
	./scripts/check-format

vet:
	$(GO) vet ./...

migration-check:
	./scripts/check-migrations

generated-protocol-check:
	./scripts/check-generated-protocol

worker-image-check:
	$(GO) test ./internal/architecture -run TestWorkerImageProvenanceMatchesBuildAndDependencyLocks

secret-scan:
	./scripts/check-secrets

publication-check:
	./scripts/check-publication-ready
	./scripts/test-publication-ready
	./scripts/test-secrets

publication-check-history:
	./scripts/check-publication-ready --since "$$PUBLICATION_BASE"
	$(GO) test -count=1 -run '^TestPublicBuildBaseline$$' ./test/acceptance/observabilitybuild

python-check:
	./scripts/test-python-suites

openspec-check:
	$(OPENSPEC) validate --all --strict

.PHONY: docs-check docs-check-history docs-check-tests
docs-check-tests:
	python3 -B -m unittest discover -s scripts -p test_docs_check.py

docs-check: docs-check-tests
	python3 -B scripts/docs_check.py

docs-check-history: docs-check-tests
	python3 -B scripts/docs_check.py --history

verify: docs-check fmt-check migration-check generated-protocol-check worker-image-check unit race vet integration secret-scan publication-check python-check openspec-check

codegraph-init:
	@if [ -d .codegraph ]; then \
		$(CODEGRAPH) sync .; \
	else \
		$(CODEGRAPH) init .; \
	fi

codegraph-status:
	$(CODEGRAPH) status .

codegraph-smoke: codegraph-status
	$(CODEGRAPH) explore "CreateTask Store.CreateTask internal/taskorchestration/application/create_task.go internal/taskorchestration/adapter/postgres/store.go StartWorkerRun internal/workerruntime/application/start_run.go internal/workerruntime/adapter/postgres/start_run.go"

real-provider-acceptance:
	./scripts/run-real-provider-acceptance

m2-real-provider-acceptance:
	./scripts/run-m2-real-provider-acceptance

runtime-recovery-acceptance:
	./scripts/run-runtime-recovery-acceptance

failure-acceptance:
	./scripts/run-failure-acceptance

.PHONY: local-key-check local-repository-up local-repository-down
local_compose := docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml
local-repository-up local-repository-down: local_compose += -f deploy/local/compose.repository.yaml

# Share one bootstrap even for "make -j local-env local-config". Running
# local-env on its own still works without Docker.
local-env:
ifneq ($(filter local-key-check local-up local-repository-up,$(MAKECMDGOALS)),)
	@command -v python3 >/dev/null || { echo 'python3 is required to check Compose mounts.' >&2; exit 1; }
endif
ifneq ($(filter local-config local-key-check local-up local-repository-up,$(MAKECMDGOALS)),)
	@docker compose version >/dev/null 2>&1 || { \
		echo 'Before initializing deploy/local/.env, check that docker compose version works in this shell.' >&2; exit 1; }
endif
	./deploy/local/bootstrap-env.sh

local-config: local-env
	$(local_compose) config --quiet

local-key-check: local-config
	python3 -I -B deploy/local/provider-files.py

# -T disables the TTY. Keep both preflight containers off the caller's stdin.
local-up local-repository-up: local-config
	python3 -I -B deploy/local/provider-files.py --launch $@
	$(local_compose) --profile image-build build switchback-web switchback-backend assistant-litellm worker-image
	$(local_compose) run --rm --no-deps -T assistant-litellm --check-keys </dev/null
	$(local_compose) run --rm --no-deps -T --user postgres --entrypoint /bin/sh postgres -ec '\
		cd /opt/switchback; test -x migrate-postgres.sh; \
		for f in /docker-entrypoint-initdb.d/10-switchback-init.sh migrate-postgres.sh migrations/[0-9][0-9][0-9][0-9][0-9][0-9]_*.sql; do \
			test -f "$$f"; test -r "$$f"; \
		done' </dev/null || { echo 'Check PostgreSQL bind mounts and checkout permissions. See docs/guides/local-stack.md.' >&2; exit 1; }
	./deploy/local/pin-worker-image.sh
	$(local_compose) up -d

local-down local-repository-down:
	$(local_compose) down

clean:
	rm -rf bin

SHELL := /usr/bin/env bash

export PATH := /tmp/go/bin:$(HOME)/go/bin:$(PATH)

FRONTEND_HOST ?= 0.0.0.0
FRONTEND_PORT ?= 5173
FRONTEND_STRICT_PORT ?= true
FRONTEND_PID := .dev/pids/frontend.pid
FRONTEND_LOG := .dev/logs/frontend.log
FRONTEND_URL := http://127.0.0.1:$(FRONTEND_PORT)

# ---- go-zero microservices (entrypoints live under service/<...>; cmd/ removed) ----
# Service list + go main package paths come from scripts/services.json (single
# source of truth, shared with detect-deploy-changes.py / deploy-k3s.sh / dev-up.sh).
# One python call emits "name=pkg" pairs; the rest is pure make string ops.
_SERVICES_KV := $(shell python3 -c "import json;print(' '.join('%s=%s'%(s['name'],s['package']) for s in json.load(open('scripts/services.json'))['backend']))")
BACKEND_SERVICES := $(foreach kv,$(_SERVICES_KV),$(word 1,$(subst =, ,$(kv))))
$(foreach kv,$(_SERVICES_KV),$(eval PKG_$(word 1,$(subst =, ,$(kv))) := $(word 2,$(subst =, ,$(kv)))))

CFG_resource-rpc     := service/resource/rpc/etc/resource-rpc.yaml
CFG_credit           := service/credit/etc/credit.yaml

config_for = $(if $(CFG_$(1)),$(CFG_$(1)),etc/$(1).yaml)

BIN_DIR ?= bin

.PHONY: help start stop restart backend-start backend-stop backend-restart frontend-start frontend-stop frontend-restart status test test-unit test-contract test-integration test-protocol test-all verify services build-backend

help: ## Show available make targets.
	@awk 'BEGIN {FS = ":.*## "; printf "agents_im local commands:\n"} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

start: backend-start frontend-start ## Start backend services and frontend dev server.

stop: frontend-stop backend-stop ## Stop frontend dev server and backend services.

restart: stop start ## Restart backend services and frontend dev server.

backend-start: ## Start Docker middleware, migrations, and backend APIs/WebSocket gateway.
	@scripts/dev-up.sh

backend-stop: ## Stop backend host services started by scripts/dev-up.sh.
	@scripts/dev-up.sh --stop

backend-restart: backend-stop backend-start ## Restart backend services.

frontend-start: ## Start Vite frontend dev server in the background.
	@mkdir -p .dev/pids .dev/logs
	@if [[ -f "$(FRONTEND_PID)" ]] && kill -0 "$$(cat "$(FRONTEND_PID)")" >/dev/null 2>&1; then \
		echo "frontend already running pid=$$(cat "$(FRONTEND_PID)")"; \
		echo "frontend url: $(FRONTEND_URL)"; \
		exit 0; \
	fi
	@echo "starting frontend on $(FRONTEND_URL); log=$(FRONTEND_LOG)"
	@nohup npm --prefix web run dev -- --host $(FRONTEND_HOST) --port $(FRONTEND_PORT) --strictPort=$(FRONTEND_STRICT_PORT) </dev/null > "$(FRONTEND_LOG)" 2>&1 & echo $$! > "$(FRONTEND_PID)"
	@for attempt in $$(seq 1 60); do \
		if curl --silent --fail "$(FRONTEND_URL)" >/dev/null 2>&1; then \
			echo "frontend ready: $(FRONTEND_URL)"; \
			exit 0; \
		fi; \
		sleep 1; \
	done; \
	echo "frontend did not become ready at $(FRONTEND_URL); see $(FRONTEND_LOG)" >&2; \
	exit 1

frontend-stop: ## Stop Vite frontend dev server started by this Makefile.
	@if [[ ! -f "$(FRONTEND_PID)" ]]; then \
		echo "no frontend PID file found"; \
		exit 0; \
	fi
	@pid="$$(cat "$(FRONTEND_PID)")"; \
	if [[ -n "$$pid" ]] && kill -0 "$$pid" >/dev/null 2>&1; then \
		echo "stopping frontend pid=$$pid"; \
		kill "$$pid" >/dev/null 2>&1 || true; \
	else \
		echo "frontend pid $$pid is not running"; \
	fi; \
	rm -f "$(FRONTEND_PID)"

frontend-restart: frontend-stop frontend-start ## Restart Vite frontend dev server.

status: ## Show local frontend/backend PID files and listening ports.
	@echo "PID files:"; \
	if compgen -G ".dev/pids/*.pid" >/dev/null; then \
		for f in .dev/pids/*.pid; do \
			name="$$(basename "$$f" .pid)"; pid="$$(cat "$$f")"; \
			if [[ -n "$$pid" ]] && kill -0 "$$pid" >/dev/null 2>&1; then state=running; else state=stopped; fi; \
			printf "  %-16s pid=%-8s %s\n" "$$name" "$$pid" "$$state"; \
		done; \
	else \
		echo "  none"; \
	fi
	@echo; echo "Listening ports:"; \
	ss -ltnp 2>/dev/null | awk 'NR==1 || /:(8080|8081|8082|8083|8084|8085|8086|8087|8088|8089|5173)\b/' || true

services: ## List backend microservices and their package paths.
	@$(foreach s,$(BACKEND_SERVICES),printf "  %-18s %s\n" "$(s)" "$(PKG_$(s))";)

run-%: ## Run one service in foreground (go-zero style): make run-auth-rpc
	@test -n "$(PKG_$*)" || { echo "unknown service: $*"; exit 1; }
	@cfg="$(call config_for,$*)"; \
	echo "go run $(PKG_$*) -f $$cfg"; \
	go run $(PKG_$*) -f "$$cfg"

build-%: ## Build one service binary into $(BIN_DIR): make build-auth-rpc
	@test -n "$(PKG_$*)" || { echo "unknown service: $*"; exit 1; }
	@mkdir -p $(BIN_DIR)
	@echo "building $* -> $(BIN_DIR)/$*"
	@go build -o $(BIN_DIR)/$* $(PKG_$*)

build-backend: ## Build all backend microservice binaries into $(BIN_DIR).
	@mkdir -p $(BIN_DIR)
	@$(foreach s,$(BACKEND_SERVICES),echo "building $(s)"; go build -o $(BIN_DIR)/$(s) $(PKG_$(s)) || exit 1;)

test: ## Run frontend tests, build, lint, and backend Go tests.
	@npm run frontend:test
	@npm run frontend:build
	@npm run frontend:lint
	@go list ./... | grep -v '/web/node_modules/' | xargs go test

# ---- layered test harness (scripts/test) ----
# Each target delegates to the same runner, so local and CI commands cannot
# drift. Reports land in reports/<UTC timestamp>/ (gitignored).
test-unit: ## Run L0 unit tests (go test ./... + web vitest).
	@bash scripts/test/run.sh --layer l0

test-contract: ## Run L1 contract tests (MCP golden, error codes, migrations, markers).
	@bash scripts/test/run.sh --layer l1

test-integration: ## Run L2 integration tests (needs DATABASE_URL; otherwise SKIP).
	@bash scripts/test/run.sh --layer l2

test-protocol: ## Run L3 protocol smoke (needs BASE_URL/MCP_BASE_URL/WS_URL; otherwise SKIP).
	@bash scripts/test/run.sh --layer l3

test-all: ## Run L0-L3 (keep going on failure) and summarise the reports.
	@bash scripts/test/run.sh --layer l0,l1,l2,l3 --ci

verify: test ## Run full local static verification.
	@bash scripts/verify-static.sh
	@docker compose config >/dev/null
	@git diff --check
	@echo "verification passed"

.PHONY: help run run-stickers run-tools build test test-int test-cover test-e2e test-e2e-unit test-scopes lint db-up migrate sqlc docs

# Packages by scope: code shared by the bots, and each bot. CI tests each scope in
# its own job, and a bot's deploy waits only for core and its own tests.
# SCOPE=all (the default) is every package; test-scopes checks the four cover it.
SCOPE_core       := ./cmd/docsgen/... ./internal/platform/... ./migrations/... ./tests/...
SCOPE_docsbot    := ./cmd/docsbot/... ./internal/docsbot/...
SCOPE_stickerbot := ./cmd/stickerbot/... ./internal/stickerbot/...
SCOPE_toolsbot   := ./cmd/toolsbot/... ./internal/toolsbot/...
SCOPE ?= all
PKGS := $(if $(filter all,$(SCOPE)),./...,$(SCOPE_$(SCOPE)))
ifeq ($(PKGS),)
$(error unknown SCOPE=$(SCOPE): use all, core, docsbot, stickerbot or toolsbot)
endif


help:  ## список команд
	@grep -E '^[a-z0-9-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  make %-13s %s\n", $$1, $$2}'

run:    ## Запуск сервиса
	go run ./cmd/docsbot

run-stickers:  ## Запуск Most Stickers
	go run ./cmd/stickerbot

run-tools:  ## Запуск Most Tools
	go run ./cmd/toolsbot

build:      ## собрать пакеты; SCOPE=core|docsbot|stickerbot|toolsbot
	go build $(PKGS)

test:       ## unit-тесты: -race и случайный порядок (без Docker); SCOPE=core|docsbot|stickerbot|toolsbot
	go test -race -shuffle=on -count=1 $(PKGS)

test-int:   ## integration-тесты (нужен Docker); SCOPE=core|docsbot|stickerbot|toolsbot
	go test -tags=integration -count=1 $(PKGS)

test-scopes:  ## проверить, что каждый пакет ровно в одном SCOPE_*
	@test "$$(go list ./... | sort)" = "$$({ go list $(SCOPE_core); go list $(SCOPE_docsbot); go list $(SCOPE_stickerbot); go list $(SCOPE_toolsbot); } | sort)" \
		|| { echo "every package must be in exactly one SCOPE_* (makefile)"; exit 1; }

# Coverage of internal/ by unit and integration tests together: go test merges the
# blocks of all test binaries into one profile. Generated and test-support code is left out.
test-cover:   ## покрытие unit + integration по пакетам, итог в coverage.out (нужен Docker)
	go test -tags=integration -count=1 -coverpkg=./internal/... -coverprofile=coverage.out ./...
	@awk 'NR > 1 && $$1 !~ /sql\.go|postgres\/(db|models)\.go|\/docsbottest\/|\/dbtest\// { \
		pkg = $$1; sub(/:.*/, "", pkg); sub(/^github.com\/alexe0110\/most-app\//, "", pkg); sub(/\/[^\/]+$$/, "", pkg); \
		if (!($$1 in stmts)) { stmts[$$1] = $$2; owner[$$1] = pkg } \
		if ($$3 > hits[$$1]) hits[$$1] = $$3 } \
	END { \
		for (b in stmts) { all[owner[b]] += stmts[b]; if (hits[b] > 0) hit[owner[b]] += stmts[b] } \
		printf "%-45s %7s %9s\n", "package", "stmts", "covered"; \
		for (p in all) { printf "%-45s %7d %8.1f%%\n", p, all[p], 100 * hit[p] / all[p] | "sort -k1,1"; total += all[p]; covered += hit[p] } \
		close("sort -k1,1"); \
		printf "%-45s %7d %8.1f%%\n", "total", total, 100 * covered / total }' coverage.out

test-e2e:   ## локальный E2E с реальным Telegram; BOT=files|stickers SCENARIO=f1..f5|s1|s2 [PROVIDER=none|google|yandex]
	@scenario=$$(echo "$(SCENARIO)" | tr '[:upper:]' '[:lower:]'); \
	case "$(BOT):$$scenario" in files:f[1-5]|stickers:s[12]) ;; \
		*) echo "Укажи сценарий: BOT=files SCENARIO=f1..f5 или BOT=stickers SCENARIO=s1|s2"; exit 1 ;; esac; \
	cd tests/e2e && E2E_PROVIDER="$(PROVIDER)" PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 PYTEST_ADDOPTS= \
		uv run --locked pytest "test_$(BOT).py::test_$$scenario"

test-e2e-unit:  ## unit-тесты кода E2E: без Telegram, терминала и конфига
	cd tests/e2e && PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 PYTEST_ADDOPTS= uv run --locked pytest --assert=rewrite unit

lint:   ## Линтеры
	golangci-lint run

db-up:  ## Поднять postgres
	docker compose up -d postgres

migrate:  ## Применить миграции Most Files и Most Stickers (goose и River у Most Files) через их бинарники
	@test -n "$(DATABASE_URL)" || { echo "DATABASE_URL не задан — выполни: set -a; source .env; set +a"; exit 1; }
	BOT=docsbot go run ./cmd/docsbot migrate
	BOT=stickerbot go run ./cmd/stickerbot migrate

sqlc:  ## Сгенерировать код из SQL (нужен sqlc CLI)
	sqlc generate

docs:  ## сгенерировать docs/generated (env, команды ботов)
	go run ./cmd/docsgen

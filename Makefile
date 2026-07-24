# Локальный запуск и проверка (подробности — RUNNING.md).
GO := $(shell command -v $(HOME)/.go-sdk/go/bin/go 2>/dev/null || echo go)

.PHONY: help install dev dev-hub dev-linked dev-all-up weather \
        build build-hub build-all \
        test test-player test-hub check clean

## help — список целей (по умолчанию)
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## /  /'

## install — npm-зависимости фронтендов (renderer, admin, hub/admin)
install:
	cd renderer  && npm install
	cd admin     && npm install
	cd hub/admin && npm install

## dev — плеер: backend :8080 + renderer :5173 + admin :5174
dev:
	scripts/dev.sh

## dev-hub — hub: backend :9090 + admin :5175 (NATS не нужен)
dev-hub:
	scripts/dev-hub.sh

## dev-all-up — ВСЯ связка одной командой: weather + hub + плеер(привязан) + renderer/admin
dev-all-up:
	scripts/dev-all.sh

## dev-linked — только плеер, привязанный к уже поднятому hub :9090 (экран станет online)
dev-linked:
	@id=$$(sqlite3 hub/backend/hub.db "SELECT id FROM players WHERE mode='pull' AND COALESCE(pull_token,'')<>'' ORDER BY name LIMIT 1" 2>/dev/null); \
	tok=$$(sqlite3 hub/backend/hub.db "SELECT pull_token FROM players WHERE mode='pull' AND COALESCE(pull_token,'')<>'' ORDER BY name LIMIT 1" 2>/dev/null); \
	if [ -z "$$id" ]; then echo "нет pull-плеера в hub/backend/hub.db (или нет sqlite3) — создай экран в hub admin"; exit 1; fi; \
	echo "привязка плеера $$id → hub :9090"; \
	HUB_URL=http://localhost:9090 HUB_TOKEN=$$tok PLAYER_ID=$$id scripts/dev.sh

## weather — weather-сервис на :8090 (для температурного виджета, spec_14)
weather:
	cd hub/backend && WEATHER_ADDR=:8090 $(GO) run ./cmd/weather

## build — плеер single-binary → bin/ledcast
build:
	scripts/build.sh

## build-hub — hub single-binary → bin/ledcast-hub
build-hub:
	scripts/build-hub.sh

## build-all — собрать плеер и hub
build-all: build build-hub

## test — Go-тесты плеера и hub
test: test-player test-hub

## test-player — Go-тесты плеера
test-player:
	cd backend && $(GO) test ./...

## test-hub — Go-тесты hub
test-hub:
	cd hub/backend && $(GO) test ./...

## check — типизация фронтендов + логика виджетов рендерера
check:
	cd renderer  && npx tsc --noEmit && node src/zones/widget.check.ts && node src/catalog.check.ts
	cd admin     && npx tsc --noEmit
	cd hub/admin && npx tsc --noEmit

## clean — сброс локальных БД и медиа (плеер + hub)
clean:
	rm -f  backend/ledcast.db backend/ledcast.db-*
	rm -rf backend/media
	rm -f  hub/backend/hub.db hub/backend/hub.db-*
	rm -rf hub/backend/hub-media

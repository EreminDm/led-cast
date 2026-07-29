# Makefile деплоя hub (spec_12). Управляет Docker-стеком hub+nats+caddy на сервере.
#
# Первый запуск:  sudo make bootstrap  →  make secrets  →  (правки .env)  →  make up
SHELL := /bin/bash
COMPOSE := docker compose

.DEFAULT_GOAL := help
.PHONY: help bootstrap secrets build up down restart logs ps backup guard

help: ## показать команды
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-10s\033[0m %s\n",$$1,$$2}'

bootstrap: ## Docker + compose + swap + firewall (голый Ubuntu, sudo, один раз)
	@bash ./bootstrap.sh

secrets: ## сгенерить .env (случайные токены) + NATS creds (nsc в nats-box)
	@bash ./gen-secrets.sh $(TENANTS)

tenant-creds: ## NATS-креды клиента: make tenant-creds TENANTS="t_ABC t_DEF" (spec_18 §6.6.2)
	@docker run --rm -v "$(PWD)/nats:/work" natsio/nats-box:latest sh /work/gen-creds.sh $(TENANTS)

build: ## собрать образ hub
	$(COMPOSE) build

up: guard ## поднять стек (собрать при необходимости)
	$(COMPOSE) up -d --build
	@echo "hub admin: http://<домен-или-IP>/admin   ·   nats: :4222"

down: ## остановить стек (тома с данными сохраняются)
	$(COMPOSE) down

restart: ## перезапустить сервисы
	$(COMPOSE) restart

logs: ## живой хвост логов всех сервисов
	$(COMPOSE) logs -f --tail=100

ps: ## статус контейнеров
	$(COMPOSE) ps

backup: ## дамп hub.db + tar медиатеки в ./backups/
	@bash ./backup.sh

guard: ## проверка предусловий перед up (.env + NATS creds)
	@test -f .env             || { echo "нет .env → make secrets"; exit 1; }
	@test -f nats/resolver.conf   || { echo "нет nats/resolver.conf → make secrets"; exit 1; }
	@test -f nats/creds/hub.creds || { echo "нет nats/creds/hub.creds → make secrets"; exit 1; }

GOBIN  := $(HOME)/.go-sdk/go/bin/go
GODOC  := $(HOME)/go/bin/godoc
GOPATH := $(HOME)/go

.PHONY: docs docs-serve docs-clean build test

## docs — генерирует Markdown-документацию в hub/docs/ из Go-комментариев
docs:
	cd backend && $(GOBIN) run ./cmd/docgen
	@echo ""
	@echo "Документация: hub/docs/README.md"

## docs-serve — запускает godoc-сервер на http://localhost:6060
## (навигация: http://localhost:6060/pkg/ledcasthub/)
docs-serve:
	@echo "Открой: http://localhost:6060/pkg/ledcasthub/"
	cd backend && GOPATH=$(GOPATH) $(GODOC) -http=:6060

## docs-clean — удаляет сгенерированную документацию
docs-clean:
	rm -rf docs/backend docs/README.md

## build — собирает бинарь hub
build:
	cd backend && $(GOBIN) build -o ../bin/ledcast-hub ./cmd/ledcast-hub

## test — запускает тесты бэкенда
test:
	cd backend && $(GOBIN) test ./internal/...

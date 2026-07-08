# `ledcasthub/internal/static`

Package static встраивает собранный admin hub в бинарь (spec_6 §3). Сборка
копируется в ./admin скриптом scripts/build-hub.sh.

## Переменные

```go
var adminFS embed.FS
```

## Функции пакета

### `AdminHandler`

AdminHandler отдаёт admin-SPA hub под префиксом /admin.

```go
func AdminHandler() http.Handler
```

### `spaHandler`

spaHandler обслуживает SPA из root, срезая prefix; неизвестные пути → index.html.

```go
func spaHandler(root fs.FS, prefix string) http.Handler
```


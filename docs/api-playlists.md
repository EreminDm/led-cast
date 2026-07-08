# ledcast — Remote Playlist API

Справочник по удалённому управлению плейлистами по HTTP. Реализует
[`specs/spec_2_remote_playlists.md`](../specs/spec_2_remote_playlists.md).

- **Базовый URL:** `http://<host>:8080` (порт задаётся флагом `--addr`).
- **Префикс:** все эндпоинты под `/api`.
- **Формат:** запрос и ответ — JSON (`Content-Type: application/json`).
- **Кодировка:** UTF-8.

### Интерактивная документация (Swagger UI)

Тот же API доступен прямо в браузере — Swagger UI встроен в бинарь (работает
офлайн, без CDN):

- **Swagger UI:** `http://<host>:8080/api/docs/` — листать эндпоинты, нажать
  **Authorize** (ввести токен) и выполнять запросы кнопкой *Try it out*.
- **OpenAPI-спека (сырьё для Postman/codegen):** `http://<host>:8080/api/openapi.yaml`

Этот markdown — текстовый дубль того же контракта.

---

## 1. Аутентификация

Защита включается, когда у backend задан токен — флагом `--api-token <token>`
или переменной окружения `LEDCAST_API_TOKEN`. Если токен **не задан**, сервер
работает открыто (режим разработки) и пишет предупреждение в лог.

Когда токен задан:

- **Мутирующие** запросы (`POST`, `PUT`, `PATCH`, `DELETE`) обязаны нести
  заголовок:
  ```
  Authorization: Bearer <token>
  ```
- **Чтения** (`GET`) открыты без токена — их использует локальный
  renderer/admin.
- Нет токена или он неверный → `401 UNAUTHORIZED`.

```bash
# пример мутирующего запроса с токеном
curl -X POST http://host:8080/api/playlists \
  -H "Authorization: Bearer secret123" \
  -H "Content-Type: application/json" \
  -d '{"id":"promo","loop":true,"items":[]}'
```

> Токен передаётся в открытом виде — используйте за TLS-прокси (caddy/nginx)
> или в доверенной сети/VPN.

---

## 2. Модель ошибок

Все ошибки возвращаются единым телом. Поле `error` — человекочитаемое описание,
`code` — машинно-читаемый код для обработки на стороне клиента. Некоторые ошибки
несут дополнительные поля (напр. `missingAssets`, `zones`).

```json
{
  "error": "playlist references assets missing from media library",
  "code": "MISSING_ASSETS",
  "missingAssets": ["as_123", "asset-x"]
}
```

| `code` | HTTP | Когда возникает | Доп. поля |
|---|---|---|---|
| `MISSING_ASSETS` | 422 | Плейлист ссылается на ассеты, которых нет в медиатеке | `missingAssets: string[]` |
| `PLAYLIST_IN_USE` | 409 | Удаление плейлиста, привязанного к зоне | `zones: string[]` |
| `NOT_FOUND` | 404 | Плейлист не найден | — |
| `BAD_REQUEST` | 400 | Некорректный JSON / пустой `id` | — |
| `UNAUTHORIZED` | 401 | Нет/неверный токен | — |

---

## 3. Доменная модель

### Playlist

| Поле | Тип | Описание |
|---|---|---|
| `id` | string | Идентификатор плейлиста (уникальный, задаётся клиентом) |
| `loop` | bool | Зацикливать ли воспроизведение |
| `items` | `PlaylistItem[]` | Элементы по порядку воспроизведения |
| `ready` | bool *(только в ответе)* | `true`, если все ассеты есть в медиатеке |
| `missingAssets` | string[] *(только в ответе)* | Недостающие ассеты; присутствует, когда есть чего не хватает |

> `ready` и `missingAssets` **вычисляются сервером** на чтении — их не нужно
> присылать в запросах (если пришлёте — игнорируются, не сохраняются).

### PlaylistItem

| Поле | Тип | Обяз. | По умолчанию | Описание |
|---|---|---|---|---|
| `assetId` | string | да | — | Основной медиаассет (см. `GET /api/assets`) |
| `durSec` | int | нет | `0` | Длительность показа, сек. `0` для видео = его собственная длина |
| `fit` | string | нет | `"cover"` | Вписывание: `"cover"` или `"contain"` |
| `overlay` | string | нет | `""` | Альфа-оверлей, играющий **одновременно** с основным контентом. `""` = нет |
| `overlayTarget` | string | нет | `"ad_overlay"` | Куда показывать оверлей: `"ad_overlay"` (над зоной рекламы) или `"fullscreen"` (на весь экран) |

Пример объекта `Playlist`:

```json
{
  "id": "promo",
  "loop": true,
  "items": [
    { "assetId": "as_7fd1dd72", "durSec": 30, "fit": "cover",
      "overlay": "asset-overlay", "overlayTarget": "fullscreen" },
    { "assetId": "asset-c1", "durSec": 5, "fit": "cover" }
  ]
}
```

---

## 4. Эндпоинты

### 4.1 Список плейлистов

```
GET /api/playlists
```

Возвращает массив всех плейлистов, у каждого проставлены `ready` /
`missingAssets`.

**200 OK**
```json
[
  { "id": "pl-ad", "loop": true, "items": [ ... ], "ready": true },
  { "id": "draft1", "loop": true, "items": [ ... ], "ready": false,
    "missingAssets": ["ghost-999"] }
]
```

```bash
curl http://host:8080/api/playlists
```

---

### 4.2 Получить один плейлист

```
GET /api/playlists/{id}
```

| Ответ | Когда |
|---|---|
| `200 OK` — объект `Playlist` | найден |
| `404 NOT_FOUND` | не найден |

```bash
curl http://host:8080/api/playlists/promo
```

---

### 4.3 Создать / перезаписать (по id из тела)

```
POST /api/playlists
```
*Требует токен.* Тело — объект `Playlist` (поле `id` обязательно). `items`
заменяются **целиком** (полная перезапись, транзакция).

**Query-параметры**

| Параметр | Значение | Эффект |
|---|---|---|
| `allowMissing` | `true` | Сохранить, даже если часть медиа ещё не загружена (черновик). Плейлист сохранится с `ready:false`. Без параметра отсутствие медиа → `422 MISSING_ASSETS` |

| Ответ | Когда |
|---|---|
| `200 OK` — сохранённый `Playlist` (с `ready`/`missingAssets`) | успех |
| `400 BAD_REQUEST` | кривой JSON или пустой `id` |
| `422 MISSING_ASSETS` | ссылается на отсутствующие ассеты (без `allowMissing`) |
| `401 UNAUTHORIZED` | нет/неверный токен |

```bash
# строгий режим
curl -X POST http://host:8080/api/playlists \
  -H "Authorization: Bearer secret123" -H "Content-Type: application/json" \
  -d '{"id":"promo","loop":true,"items":[{"assetId":"asset-c1","durSec":5,"fit":"cover"}]}'

# черновик (медиа ещё догружается)
curl -X POST "http://host:8080/api/playlists?allowMissing=true" \
  -H "Authorization: Bearer secret123" -H "Content-Type: application/json" \
  -d '{"id":"promo","loop":true,"items":[{"assetId":"not-yet-uploaded"}]}'
```

> Если плейлист в момент сохранения **крутится в зоне**, обновление
> рассылается рендереру на лету (зона мгновенно подхватывает новый список).

---

### 4.4 Создать / перезаписать (по id из пути)

```
PUT /api/playlists/{id}
```
*Требует токен.* Идентично `POST`, но `id` берётся из пути (значение `id` в
теле игнорируется). Поддерживает тот же `?allowMissing=true`.

```bash
curl -X PUT http://host:8080/api/playlists/promo \
  -H "Authorization: Bearer secret123" -H "Content-Type: application/json" \
  -d '{"loop":false,"items":[{"assetId":"asset-c2","durSec":8,"fit":"contain"}]}'
```

---

### 4.5 Удалить плейлист

```
DELETE /api/playlists/{id}
```
*Требует токен.*

| Ответ | Когда |
|---|---|
| `204 No Content` | удалён (элементы уходят каскадом) |
| `409 PLAYLIST_IN_USE` | плейлист привязан к зоне — сначала деактивируйте его (spec_4); тело содержит `zones` |
| `404 NOT_FOUND` | плейлиста нет |
| `401 UNAUTHORIZED` | нет/неверный токен |

```bash
curl -X DELETE http://host:8080/api/playlists/promo \
  -H "Authorization: Bearer secret123"
```

`409`-ответ:
```json
{ "error": "playlist is bound to active zone(s)",
  "code": "PLAYLIST_IN_USE", "zones": ["zone-ad"] }
```

---

### 4.6 Проверить готовность (без изменений)

```
GET /api/playlists/{id}/validate
```

Проверяет наличие всех медиа плейлиста, **ничего не меняя**. Удобно для поллинга
перед активацией: дождаться `ready:true`, затем активировать (spec_4).

**200 OK**
```json
{ "id": "promo", "ready": false, "missingAssets": ["ghost-999"] }
```

| Ответ | Когда |
|---|---|
| `200 OK` — `{ id, ready, missingAssets }` | плейлист есть |
| `404 NOT_FOUND` | плейлиста нет |

```bash
curl http://host:8080/api/playlists/promo/validate
```

---

## 5. Вспомогательное: какие ассеты есть в медиатеке

Чтобы знать корректные `assetId` для `items`, читайте каталог:

```
GET /api/assets
```

**200 OK** — массив `Asset`:
```json
[
  { "id": "asset-c1", "kind": "image", "path": "...", "thumb": "...",
    "width": 720, "height": 768, "durationS": 0, "createdAt": "..." }
]
```

`kind` ∈ `video | image | alpha_video | widget`. Для альфа-оверлеев (`overlay`)
используйте ассеты с `kind` = `image` или `alpha_video`.

Удалённая загрузка медиа в библиотеку описана отдельно (spec_3 — торрент-подобная
синхронизация). Ручная загрузка: `POST /api/assets` (multipart, поле `file`).

---

## 6. Типовой сценарий оркестрации

```
1. (spec_3) Залить нужные медиафайлы в медиатеку удалённой машины.
2. GET /api/assets                     → узнать id загруженных ассетов
3. POST /api/playlists                 → создать плейлист из этих ассетов
   └─ 422 MISSING_ASSETS?              → медиа ещё не догрузилось, повторить позже
4. GET /api/playlists/{id}/validate    → дождаться "ready": true
5. (spec_4) активировать плейлист на нужную зону
```

---

## 7. Краткий справочник кодов ответа

| Код | Значение в этом API |
|---|---|
| `200` | Успех (чтение / сохранение) |
| `204` | Успех без тела (удаление) |
| `400` | Невалидный запрос (`BAD_REQUEST`) |
| `401` | Не авторизован (`UNAUTHORIZED`) |
| `404` | Не найдено (`NOT_FOUND`) |
| `409` | Конфликт состояния (`PLAYLIST_IN_USE`) |
| `422` | Ссылки на отсутствующие медиа (`MISSING_ASSETS`) |
| `500` | Внутренняя ошибка сервера |

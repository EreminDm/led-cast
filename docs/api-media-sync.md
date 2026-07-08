# ledcast — Remote Media Sync API (торрент-подобная загрузка)

Удалённая загрузка медиафайлов в медиатеку плеера по чанкам, с проверкой
целостности. Реализует [`specs/spec_3_remote_media_sync.md`](../specs/spec_3_remote_media_sync.md).
Дополняет, **не отменяет**, ручную загрузку `POST /api/assets` (multipart).

- **База:** `http://<host>:8080`, префикс `/api`.
- **Интерактивно:** Swagger UI на `/api/docs/` (тег **transfers**).
- **Аутентификация:** bearer-токен на мутациях (см. [api-playlists.md §1](api-playlists.md)).

---

> ## ⚠️ Важно для реального деплоя: `--transfer-allow-private`
>
> **Pull с источника в локальной сети (приватный IP) по умолчанию ЗАБЛОКИРОВАН**
> SSRF-защитой. Анонс с `source.url`, указывающим на приватный/loopback/link-local
> адрес (`10.x`, `192.168.x`, `172.16–31.x`, `127.x`, `169.254.x`), вернёт
> **`400 BAD_SOURCE`** и передача не начнётся.
>
> Так как удалённая машина-источник обычно стоит в той же **доверенной LAN**, для
> рабочего pull запускай backend с флагом:
> ```bash
> ledcast --transfer-allow-private   # (или с другими флагами деплоя)
> ```
> Push-режим этим не затронут (там источника нет). Подробнее — §4 и `deploy/README.md`.

---

## 1. Как это работает

1. Удалённая машина **анонсирует** файл: имя, размер, `sha256` всего файла.
2. Доставка по чанкам — одна из двух схем:
   - **pull** (задан `source.url`): плеер сам тянет файл HTTP `Range`-запросами,
     параллельно. Источник должен поддерживать `Range`.
   - **push** (нет `source.url`): машина сама шлёт чанки на
     `PUT /api/transfers/{id}/chunks/{idx}`. Годится, когда плеер за NAT.
3. Когда все байты собраны — считается `sha256` всего файла и сверяется с
   анонсом. Совпало → файл идёт через ingest (§7) и **появляется в `/api/assets`**.
   Не совпало → `failed: hash_mismatch`, staging вычищается.

**Resume:** передача переживает прерывание/рестарт — докачиваются только
недостающие чанки (по таблице `transfer_chunks`).

### Состояния

```
announced → downloading → verifying → ingesting → ready
                  └──────────┴───────────┴──→ failed(reason) | canceled
```

| status | смысл |
|---|---|
| `announced` | запись создана; push ждёт чанки, pull стартует воркер |
| `downloading` | идёт приём чанков (`received`/`percent`/`chunksDone`) |
| `verifying` | все чанки на месте, считаем общий sha256 |
| `ingesting` | хеш сошёлся, гоним через ffmpeg-ingest |
| `ready` | зарегистрирован `Asset` (поле `assetId`) |
| `failed` | `reason`: `hash_mismatch`/`source_error`/`ingest_error`/`disk_full` |
| `canceled` | отменён `DELETE` |

---

## 2. Эндпоинты

| Метод | Путь | |
|---|---|---|
| POST | `/api/transfers` | анонс (старт) |
| GET | `/api/transfers` | список со статусами |
| GET | `/api/transfers/{id}` | прогресс одной передачи |
| DELETE | `/api/transfers/{id}` | отмена + очистка staging |
| PUT | `/api/transfers/{id}/chunks/{idx}` | приём чанка (только push) |

### Анонс — `POST /api/transfers`
*Требует токен.* Тело:
```jsonc
{
  "name": "promo.mp4",
  "size": 26664605,
  "sha256": "aa69d2bf…",          // обязателен: sha256 всего файла
  "chunkSize": 8388608,           // опц.; клампится в [1 MiB, 64 MiB], дефолт 8 MiB
  "kind": "video",                // опц.; хинт ingest
  "source": {                     // присутствует → pull; отсутствует → push
    "url": "http://remote:9000/files/promo.mp4",
    "headers": { "Authorization": "Bearer …" }
  },
  "chunks": [ { "idx": 0, "size": 8388608, "sha256": "…" } ]  // опц. манифест
}
```
Ответ `201` — объект `Transfer` (с `mode`, `chunkSize`, `chunksTotal`).

| Ошибка | code | когда |
|---|---|---|
| 400 | `BAD_REQUEST` / `BAD_SOURCE` | плохой name/size/sha256 или приватный source-host |
| 413 | `TOO_LARGE` | size > `--max-transfer-bytes` |
| 429 | `TOO_MANY_TRANSFERS` | превышен `--max-transfers` |
| 507 | `DISK_FULL` | мало места на диске |

### Приём чанка (push) — `PUT /api/transfers/{id}/chunks/{idx}`
*Требует токен.* Тело — **сырые байты** чанка `idx` (`application/octet-stream`).
Опц. заголовок `X-Chunk-Sha256` — немедленная сверка чанка. Идемпотентно
(повторный PUT перезаписывает). Когда приняты все чанки — авто-переход в
`verifying`. Ответ `200` — `Transfer` с прогрессом.

### Прогресс — `GET /api/transfers/{id}`
```json
{ "transferId":"tr_a1b2","name":"promo.mp4","mode":"pull","status":"downloading",
  "size":26664605,"received":12582912,"percent":47.2,"chunkSize":8388608,
  "chunksDone":3,"chunksTotal":7,"assetId":null,"reason":null }
```

---

## 3. Примеры

### Push (нам шлют чанки)
```bash
B=http://host:8080; T="Authorization: Bearer secret123"
SHA=$(shasum -a 256 promo.mp4 | awk '{print $1}'); SIZE=$(stat -f%z promo.mp4)

# 1) анонс (без source → push), чанк 1 MiB
TID=$(curl -s -X POST $B/api/transfers -H "$T" -H "Content-Type: application/json" \
  -d "{\"name\":\"promo.mp4\",\"size\":$SIZE,\"sha256\":\"$SHA\",\"chunkSize\":1048576,\"kind\":\"video\"}" \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["transferId"])')

# 2) нарезать и залить чанки по порядку
split -b 1048576 promo.mp4 chunk_
idx=0; for f in $(ls chunk_* | sort); do
  curl -s -X PUT "$B/api/transfers/$TID/chunks/$idx" -H "$T" --data-binary @"$f" >/dev/null
  idx=$((idx+1))
done

# 3) дождаться ready
curl -s "$B/api/transfers/$TID"      # status → verifying → ingesting → ready (+assetId)
```

### Pull (мы тянем с источника)
```bash
# источник отдаёт promo.mp4 с поддержкой Range
curl -s -X POST $B/api/transfers -H "$T" -H "Content-Type: application/json" -d '{
  "name":"promo.mp4","size":26664605,"sha256":"aa69…",
  "source":{"url":"http://remote:9000/promo.mp4"}
}'
# дальше плеер качает сам; следим: GET /api/transfers/{id}
```

> **LAN-источник.** По умолчанию pull с приватных/loopback адресов запрещён
> (SSRF-защита). Для доверенной локальной сети запустите backend с флагом
> `--transfer-allow-private`.

---

## 4. Лимиты (флаги backend)

| Флаг | Дефолт | Назначение |
|---|---|---|
| `--max-transfer-bytes` | 2 GiB | предел размера одной передачи |
| `--max-transfers` | 3 | одновременных активных передач |
| `--transfer-concurrency` | 4 | параллельных чанков при pull |
| `--transfer-allow-private` | false | разрешить pull с приватных/loopback адресов |

Staging хранится в `<media>/.transfers/<id>.part` и удаляется по
`ready`/`failed`/`canceled`.

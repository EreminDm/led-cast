# ledcast — Remote Activation API (активация плейлиста на зону)

Удалённая активация и деактивация плейлистов на зонах LED-плеера по HTTP.
Реализует [`specs/spec_4_remote_activation.md`](../specs/spec_4_remote_activation.md).

- **База:** `http://<host>:8080`, префикс `/api`.
- **Интерактивно:** Swagger UI на `/api/docs/` (тег **zones**).
- **Аутентификация:** bearer-токен на мутациях (см. [api-playlists.md §1](api-playlists.md)).

---

## 1. Идея

Финальный шаг оркестрации «показать вот это вот здесь»:
1. (spec_3) залить медиа → 2. (spec_2) создать плейлист → **3. активировать его на зону**.

Правила:
- **Гейт по медиа:** активация возможна только если **все** медиа плейлиста есть в
  медиатеке. Иначе — `409 MISSING_ASSETS` со списком недостающих; зона **не меняется**.
- **Адресация зоны обязательна:** зона указывается в пути (`{id}`). Несуществующая
  зона → `404`.
- Деактивация снимает плейлист — зона плавно **гаснет** (фейд в чёрное).
- Изменения видны в работающем рендере **мгновенно** (через WebSocket, без перезагрузки).

Зоны seed-композиции: `zone-info`, `zone-social`, `zone-ad`.

---

## 2. Эндпоинты

| Метод | Путь | |
|---|---|---|
| GET | `/api/zones` | список зон + привязка/готовность |
| POST | `/api/zones/{id}/activate` | активировать плейлист (с гейтом) |
| POST | `/api/zones/{id}/deactivate` | снять плейлист (зона гаснет) |
| PUT | `/api/zones/{id}/playlist` | legacy: то же, через тот же гейт; пустой `playlistId` = снять |

### Список зон — `GET /api/zones`
```json
[
  { "zoneId": "zone-ad",   "kind": "ad",     "playlistId": "pl-ad", "active": true,  "ready": true,  "missingAssets": [] },
  { "zoneId": "zone-info", "kind": "info",   "playlistId": "",      "active": false, "ready": true,  "missingAssets": [] }
]
```

### Активация — `POST /api/zones/{id}/activate`
*Требует токен.* Тело: `{ "playlistId": "pl-ad" }`

| Ответ | когда |
|---|---|
| `200` `{zoneId, playlistId, active:true}` | активировано |
| `404 NOT_FOUND` | зона или плейлист не найдены |
| `409 MISSING_ASSETS` + `missingAssets[]` | у плейлиста не хватает медиа; зона не изменилась |
| `401 UNAUTHORIZED` | нет/неверный токен |

### Деактивация — `POST /api/zones/{id}/deactivate`
*Требует токен.* Без тела. Идемпотентно.

| Ответ | когда |
|---|---|
| `200` `{zoneId, active:false}` | снято (зона гаснет) |
| `404 NOT_FOUND` | зона не найдена |

---

## 3. Примеры

```bash
B=http://host:8080; T="Authorization: Bearer secret123"

# что сейчас на зонах
curl -s $B/api/zones

# активировать pl-ad на зоне рекламы
curl -s -X POST $B/api/zones/zone-ad/activate \
  -H "$T" -H "Content-Type: application/json" -d '{"playlistId":"pl-ad"}'

# попытка активировать «сырой» плейлист (нет медиа) → 409 со списком
# {"code":"MISSING_ASSETS","missingAssets":["asset-x"], ...}

# погасить зону
curl -s -X POST $B/api/zones/zone-ad/deactivate -H "$T"
```

> **Почему 409, а не 422.** При сохранении плейлиста (spec_2) некорректно **тело
> запроса** → `422`. При активации тело корректно, но **состояние системы** не
> позволяет операцию (медиа ещё нет) → `409 Conflict`. Машинный `code`
> (`MISSING_ASSETS`) одинаковый — обрабатывайте по нему.

---

## 4. Полный цикл оркестрации

```
1. POST /api/transfers …               # (spec_3) залить медиа
2. POST /api/playlists …               # (spec_2) создать плейлист
3. GET  /api/playlists/{id}/validate   # дождаться "ready": true
4. POST /api/zones/{id}/activate       # (spec_4) показать на зоне
   └─ 409 MISSING_ASSETS? вернуться к шагу 1/3
5. POST /api/zones/{id}/deactivate     # когда нужно убрать
```

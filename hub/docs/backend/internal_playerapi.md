# `ledcasthub/internal/playerapi`

Package playerapi — HTTP-клиент hub к плееру. Hub управляет плеерами ТОЛЬКО
через удалённые API плеера (spec_2/3/4); напрямую плееры к hub не ходят.
Пакет зеркалит JSON-контракт плеера (а не импортирует его internal-пакеты —
это отдельный модуль, и так связь честно декуплена по HTTP).

## Типы

### `Client`

Client — тонкий клиент к одному плееру.

```go
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}
```

#### `New`

New создаёт клиент с разумным таймаутом.

```go
func New(baseURL, token string) *Client
```

#### `ActivateZone`

ActivateZone — POST /api/zones/{id}/activate плеера (spec_4). Может вернуть
*HTTPError с Code=="MISSING_ASSETS".

```go
func (c *Client) ActivateZone(ctx context.Context, zoneID, playlistID string) error
```

#### `AdZoneID`

AdZoneID возвращает id зоны kind=="ad" (для активации собранного плейлиста).

```go
func (c *Client) AdZoneID(ctx context.Context) (string, error)
```

#### `GetZones`

GetZones — GET /api/zones плеера (spec_4).

```go
func (c *Client) GetZones(ctx context.Context) ([]ZoneDTO, error)
```

#### `Ping`

Ping проверяет доступность плеера через GET /api/health (открытый эндпоинт).

```go
func (c *Client) Ping(ctx context.Context) error
```

#### `PushAsset`

PushAsset заливает файл на плеер торрент-подобной передачей (announce push →
чанки → sha256 → ingest) и возвращает assetId, назначенный плеером.

```go
func (c *Client) PushAsset(ctx context.Context, filePath, name, sha string, size int64, kind string) (string, error)
```

#### `PutPlaylist`

PutPlaylist — PUT /api/playlists/{id} плеера (spec_2).

```go
func (c *Client) PutPlaylist(ctx context.Context, pl PlaylistDTO) error
```

#### `announcePush`

announcePush открывает transfer на плеере (POST /api/transfers) и возвращает transferId.

```go
func (c *Client) announcePush(ctx context.Context, name, sha string, size, chunkSize int64, kind string) (string, error)
```

#### `do`

do выполняет JSON-запрос к плееру: маршалит body, ставит auth, разбирает out.
Ненулевой статус → *HTTPError с разобранным машинным кодом.

```go
func (c *Client) do(ctx context.Context, method, path string, body, out any) error
```

#### `getTransfer`

getTransfer запрашивает текущее состояние transfer'а (GET /api/transfers/{id}).

```go
func (c *Client) getTransfer(ctx context.Context, transferID string) (TransferDTO, error)
```

#### `putChunk`

putChunk загружает один чанк данных (PUT /api/transfers/{id}/chunks/{idx}).

```go
func (c *Client) putChunk(ctx context.Context, transferID string, idx int, data []byte) error
```

#### `waitReady`

waitReady опрашивает передачу до статуса ready (→ assetId) или failed/canceled.

```go
func (c *Client) waitReady(ctx context.Context, transferID string) (string, error)
```

### `HTTPError`

HTTPError — ненулевой ответ плеера с разобранным машинным кодом (spec_2 §5).

```go
type HTTPError struct {
	Status        int
	Code          string
	Message       string
	MissingAssets []string
	Body          string
}
```

#### `parseHTTPError`

parseHTTPError читает тело ответа (≤8 КБ) и заполняет *HTTPError,
пытаясь разобрать JSON с полями error/code/missingAssets.

```go
func parseHTTPError(resp *http.Response) *HTTPError
```

#### `Error`

Error реализует интерфейс error; форматирует статус, код и текст сообщения.

```go
func (e *HTTPError) Error() string
```

### `PlaylistDTO`

PlaylistDTO — тело PUT /api/playlists/{id} плеера (spec_2).

```go
type PlaylistDTO struct {
	ID    string            `json:"id"`
	Items []PlaylistItemDTO `json:"items"`
	Loop  bool              `json:"loop"`
}
```

### `PlaylistItemDTO`

PlaylistItemDTO — элемент плейлиста в формате плеера (spec_2). Только поля,
которые плеер ожидает (у плеера decodeJSON с DisallowUnknownFields).

```go
type PlaylistItemDTO struct {
	AssetID        string `json:"assetId"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	Overlay        string `json:"overlay"`
	OverlayTarget  string `json:"overlayTarget"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`
}
```

### `TransferDTO`

TransferDTO — вид передачи плеера (spec_3): статус + назначенный assetId.

```go
type TransferDTO struct {
	TransferID string `json:"transferId"`
	Status     string `json:"status"`
	AssetID    string `json:"assetId"`
	Reason     string `json:"reason"`
}
```

### `ZoneDTO`

ZoneDTO — элемент GET /api/zones плеера (spec_4 §3.1).

```go
type ZoneDTO struct {
	ZoneID        string   `json:"zoneId"`
	Kind          string   `json:"kind"`
	PlaylistID    string   `json:"playlistId"`
	Active        bool     `json:"active"`
	Ready         bool     `json:"ready"`
	MissingAssets []string `json:"missingAssets"`
}
```

## Функции пакета

### `truncate`

truncate обрезает строку s до n байт.

```go
func truncate(s string, n int) string
```


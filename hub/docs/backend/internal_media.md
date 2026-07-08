# `ledcasthub/internal/media`

Package media — медиатека hub (spec_6 §7). Креативы хранятся «как есть»
(без перекодирования): ffprobe для метаданных, sha256 для верификации при
push (spec_3), thumbnail для планнера. Нормализацию делает плеер при приёме.

## Типы

### `Config`

Config — параметры медиатеки.

```go
type Config struct {
	FFmpeg   string
	FFprobe  string
	MediaDir string // корень hub-media
	Timeout  time.Duration
}
```

### `Library`

Library ингестит и хранит креативы.

```go
type Library struct {
	cfg Config
}
```

#### `New`

New создаёт Library с дефолтами для путей к ffmpeg/ffprobe и таймаута.

```go
func New(cfg Config) *Library
```

#### `Ingest`

Ingest сохраняет staged-файл в медиатеку: probe → copy → sha256 → thumbnail.
name — оригинальное имя файла; kindHint переопределяет авто-детект (может быть "").

```go
func (l *Library) Ingest(ctx context.Context, srcPath, name, kindHint string) (model.Asset, error)
```

#### `Remove`

Remove удаляет файлы ассета (файл + thumbnail) с диска.

```go
func (l *Library) Remove(a model.Asset)
```

#### `libDir`

libDir возвращает абсолютный путь к директории хранения файлов медиатеки.

```go
func (l *Library) libDir() string
```

#### `makeThumbnail`

makeThumbnail извлекает один кадр из src на позиции seek секунд и сохраняет
в dst с масштабированием до ширины 320px.

```go
func (l *Library) makeThumbnail(ctx context.Context, src, dst, kind string, seek float64) error
```

#### `probe`

probe вызывает ffprobe и возвращает метаданные первого видео/изображения-потока.

```go
func (l *Library) probe(ctx context.Context, path string) (probeResult, error)
```

### `assetKind`

Kinds ассета по ffprobe (совпадают со строками плеера).

```go
type assetKind string
```

### `probeResult`

```go
type probeResult struct {
	CodecName string
	PixFmt    string
	Width     int
	Height    int
	Duration  float64
	HasAlpha  bool
	IsVideo   bool
}
```

## Функции пакета

### `copyFile`

copyFile копирует src → dst с fsync для гарантии записи на диск.

```go
func copyFile(src, dst string) error
```

### `fileSHA256`

fileSHA256 возвращает hex-SHA256 и размер файла в байтах.

```go
func fileSHA256(path string) (string, int64, error)
```

### `isImageCodec`

isImageCodec возвращает true для кодеков, характерных для статичных изображений.

```go
func isImageCodec(c string) bool
```

### `lastLines`

lastLines возвращает последние n строк из вывода команды (для диагностики в сообщениях об ошибке).

```go
func lastLines(b []byte, n int) string
```

### `newID`

newID генерирует уникальный идентификатор ассета: "as_" + 8 случайных байт в hex.

```go
func newID() string
```

### `pickExt`

pickExt определяет расширение файла из имени, затем из пути источника; иначе ".bin".

```go
func pickExt(name, src string) string
```

### `pixFmtHasAlpha`

pixFmtHasAlpha возвращает true, если пиксельный формат содержит альфа-канал.

```go
func pixFmtHasAlpha(p string) bool
```

### `resolveKind`

resolveKind определяет тип ассета из подсказки hint и ffprobe-результата.
Явная hint из {video, image, alpha_video} имеет приоритет над авто-детектом.

```go
func resolveKind(hint string, pr probeResult) string
```

### `run`

run запускает внешнюю команду с контекстом и возвращает объединённый вывод (stdout+stderr).

```go
func run(ctx context.Context, name string, args ...string) ([]byte, error)
```


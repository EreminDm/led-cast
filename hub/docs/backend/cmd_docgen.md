# `ledcasthub/cmd/docgen`

Команда docgen — генерирует Markdown-документацию для всех пакетов hub
из Go-комментариев (go/doc). Запускать из hub/backend:

	go run ./cmd/docgen

Вывод: hub/docs/README.md + hub/docs/backend/<pkg>.md

## Константы

```go
const module = "ledcasthub"
```

## Типы

### `pkgInfo`

pkgInfo — один Go-пакет: директория и import-путь.

```go
type pkgInfo struct {
	dir        string
	importPath string
}
```

#### `findPackages`

findPackages обходит cmd/ и internal/ и возвращает все пакеты с .go-файлами.

```go
func findPackages(root string) []pkgInfo
```

## Функции пакета

### `genPackageDoc`

genPackageDoc парсит пакет, строит go/doc и пишет markdown-файл.

```go
func genPackageDoc(p pkgInfo, outDir string) (string, error)
```

### `main`

```go
func main()
```

### `renderFunc`

renderFunc пишет markdown для одной функции или метода.

```go
func renderFunc(buf *bytes.Buffer, fset *token.FileSet, f *doc.Func, level int)
```

### `renderPackage`

renderPackage пишет markdown для одного пакета.

```go
func renderPackage(buf *bytes.Buffer, fset *token.FileSet, dp *doc.Package, importPath string)
```

### `renderType`

renderType пишет markdown для типа (декларация + конструкторы + методы).

```go
func renderType(buf *bytes.Buffer, fset *token.FileSet, t *doc.Type)
```

### `renderValue`

renderValue пишет markdown для группы констант или переменных.

```go
func renderValue(buf *bytes.Buffer, fset *token.FileSet, v *doc.Value)
```


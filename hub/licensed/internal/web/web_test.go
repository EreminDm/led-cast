package web

import (
	"io/fs"
	"strings"
	"testing"
)

func TestTemplatesParse(t *testing.T) {
	r, err := New()
	if err != nil {
		t.Fatalf("шаблоны не разобрались: %v", err)
	}
	for name := range layouts {
		if _, ok := r.pages[name]; !ok {
			t.Errorf("страница %q не собралась", name)
		}
	}
}

// Инлайновые стили молча блокируются нашим же CSP.
//
// style-src 'self' без 'unsafe-inline' запрещает не только теги <style>, но и
// атрибуты style="" (style-src-attr наследует style-src). Отступы, написанные
// инлайном, просто не применялись — это было видно только на скриншоте, ни один
// тест и ни одна проверка разметки такого не показывают.
//
// Ослаблять политику ради вёрстки нельзя, поэтому запрет закреплён тестом.
func TestNoInlineStylesOrScripts(t *testing.T) {
	err := fs.WalkDir(templatesFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(templatesFS, path)
		if err != nil {
			return err
		}
		src := string(b)
		if strings.Contains(src, `style="`) {
			t.Errorf("%s: атрибут style — CSP его заблокирует, используйте класс", path)
		}
		if strings.Contains(src, "<style") {
			t.Errorf("%s: тег <style> — CSP его заблокирует", path)
		}
		if strings.Contains(src, "<script") {
			t.Errorf("%s: тег <script> — на панели нет JS, и CSP стоит в script-src 'none'", path)
		}
		if strings.Contains(src, "onclick=") || strings.Contains(src, "onsubmit=") {
			t.Errorf("%s: обработчик в атрибуте — CSP его заблокирует", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Внешних ссылок быть не должно: сервер может стоять без выхода в интернет,
// а CSP запрещает любой хост, кроме своего.
func TestNoExternalReferences(t *testing.T) {
	err := fs.WalkDir(templatesFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(templatesFS, path)
		for _, bad := range []string{"http://", "https://", "//fonts.", "cdn."} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s: внешняя ссылка %q", path, bad)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Классы отступов, на которые заменены инлайновые стили, обязаны существовать.
func TestUtilityClassesExist(t *testing.T) {
	b, err := fs.ReadFile(staticFS, "static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, cls := range []string{
		".mt-sm", ".mt-md", ".mt-lg", ".mb-sm", ".mb-md", ".mb-lg",
		".disclosure", ".disclosure-body",
	} {
		if !strings.Contains(css, cls) {
			t.Errorf("в app.css нет класса %s", cls)
		}
	}
}

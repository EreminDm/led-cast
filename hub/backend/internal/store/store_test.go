package store

import (
	"path/filepath"
	"testing"
)

// openTemp открывает временную БД hub для тестов.
func openTemp(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// scopedOf — область видимости посевного клиента для тестов.
//
// Тесты обязаны ходить через Scoped, как и прод-код: если бы у них был свой
// путь в обход изоляции, они перестали бы проверять то, ради чего написаны.
func scopedOf(s *Store) *Scoped { return s.For(s.DefaultTenantID()) }

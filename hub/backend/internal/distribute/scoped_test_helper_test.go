package distribute

import "ledcasthub/internal/store"

// scopedOf — область видимости посевного клиента для тестов.
//
// Тесты обязаны ходить через Scoped, как и прод-код: если бы у них был свой
// путь в обход изоляции, они перестали бы проверять то, ради чего написаны.
func scopedOf(s *store.Store) *store.Scoped { return s.For(s.DefaultTenantID()) }

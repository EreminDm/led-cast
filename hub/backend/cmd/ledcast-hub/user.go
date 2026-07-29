package main

// CLI управления учётными записями хаба (spec_18 §11.4).
//
// Аварийный путь и первичный посев: на чистом хабе учётки ещё нет, а
// суперадминка её пришлёт только после T18.10. Работает изнутри контейнера —
// из сети этих команд не позвать.
//
//	ledcast-hub user add     -db hub.db -login successmarket -role admin
//	ledcast-hub user list    -db hub.db
//	ledcast-hub user reset   -db hub.db -login successmarket
//	ledcast-hub user disable -db hub.db -login successmarket

import (
	"crypto/rand"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// tempAlphabet и newTempPassword — близнецы одноимённых в internal/api/users.go
// (spec_18 §9.3). Дублируются, потому что CLI живёт в package main; тянуть ради
// одной функции экспорт из api не стоит, а расхождение здесь безобидно — обе
// чеканят пароль одинаковой силы.
const tempAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newTempPassword чеканит временный пароль: 16 символов = 80 бит.
func newTempPassword() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(tempAlphabet[int(b)%32])
	}
	return sb.String(), nil
}

// runUserCLI исполняет подкоманду `user`. Возвращает код выхода.
func runUserCLI(args []string) int {
	if len(args) == 0 {
		userUsage()
		return 2
	}
	sub := args[0]
	fs := flag.NewFlagSet("user "+sub, flag.ExitOnError)
	dbPath := fs.String("db", "hub.db", "путь к SQLite-базе hub")
	login := fs.String("login", "", "логин учётной записи")
	role := fs.String("role", model.RoleAdmin, "роль: admin | operator | viewer")
	tenant := fs.String("tenant", "", "идентификатор клиента; пусто = посевной")
	_ = fs.Parse(args[1:])

	db, err := store.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "открыть базу: %v\n", err)
		return 1
	}
	defer db.Close()

	switch sub {
	case "add":
		return userAdd(db, *login, *role, *tenant)
	case "list":
		return userList(db, *tenant)
	case "reset":
		return userReset(db, *login)
	case "disable":
		return userSetStatus(db, *login, model.UserDisabled)
	case "enable":
		return userSetStatus(db, *login, model.UserActive)
	default:
		userUsage()
		return 2
	}
}

func userUsage() {
	fmt.Fprint(os.Stderr, `ledcast-hub user <команда> [флаги]

  add      завести учётку и напечатать временный пароль (один раз)
  list     показать учётки клиента
  reset    выдать новый временный пароль и погасить сессии
  disable  отключить учётку
  enable   включить обратно

Флаги: -db -login -role -tenant
`)
}

func userAdd(db *store.Store, login, role, tenant string) int {
	if login == "" {
		fmt.Fprintln(os.Stderr, "нужен -login")
		return 2
	}
	if !model.ValidRole(role) {
		fmt.Fprintf(os.Stderr, "неизвестная роль %q (admin | operator | viewer)\n", role)
		return 2
	}
	if tenant == "" {
		tenant = db.DefaultTenantID()
	}
	t, err := db.GetTenant(tenant)
	if err != nil {
		fmt.Fprintf(os.Stderr, "клиент %q не найден\n", tenant)
		return 1
	}

	pw, err := newTempPassword()
	if err != nil {
		fmt.Fprintf(os.Stderr, "временный пароль: %v\n", err)
		return 1
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "хэш пароля: %v\n", err)
		return 1
	}
	id, err := store.NewUserID()
	if err != nil {
		fmt.Fprintf(os.Stderr, "идентификатор: %v\n", err)
		return 1
	}
	err = db.CreateUser(model.User{
		ID: id, TenantID: t.ID, Login: login, Role: role,
		Status: model.UserActive, PasswordHash: hash, PwEpoch: 1,
		MustChange: true, Origin: model.OriginSuperadmin,
	})
	if err == store.ErrLoginTaken {
		fmt.Fprintf(os.Stderr, "логин %q уже занят\n", login)
		return 1
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "создать учётку: %v\n", err)
		return 1
	}
	_ = db.AddEvent(model.HubEvent{
		TenantID: t.ID, UserID: id, Kind: model.EventUserCreated,
		Target: login, Detail: "cli",
	})
	printTempPassword(login, t.Name, role, pw)
	return 0
}

func userReset(db *store.Store, login string) int {
	if login == "" {
		fmt.Fprintln(os.Stderr, "нужен -login")
		return 2
	}
	u, err := db.UserByLogin(login)
	if err != nil {
		fmt.Fprintf(os.Stderr, "учётка %q не найдена\n", login)
		return 1
	}
	pw, err := newTempPassword()
	if err != nil {
		fmt.Fprintf(os.Stderr, "временный пароль: %v\n", err)
		return 1
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "хэш пароля: %v\n", err)
		return 1
	}
	if err := db.ResetUserPassword(u.ID, hash); err != nil {
		fmt.Fprintf(os.Stderr, "сброс пароля: %v\n", err)
		return 1
	}
	// Сброс — это выдача нового доступа и гашение чужих сессий. Без следа в
	// журнале на вопрос «почему меня выкинуло» ответить будет нечем.
	_ = db.AddEvent(model.HubEvent{
		TenantID: u.TenantID, UserID: u.ID, Kind: model.EventPasswordReset,
		Target: u.Login, Detail: "cli",
	})
	t, _ := db.GetTenant(u.TenantID)
	printTempPassword(u.Login, t.Name, u.Role, pw)
	return 0
}

func userSetStatus(db *store.Store, login, status string) int {
	if login == "" {
		fmt.Fprintln(os.Stderr, "нужен -login")
		return 2
	}
	u, err := db.UserByLogin(login)
	if err != nil {
		fmt.Fprintf(os.Stderr, "учётка %q не найдена\n", login)
		return 1
	}
	if err := db.SetUserStatus(u.ID, status); err != nil {
		fmt.Fprintf(os.Stderr, "сменить статус: %v\n", err)
		return 1
	}
	kind := model.EventUserDisabled
	if status == model.UserActive {
		kind = model.EventUserEnabled
	}
	_ = db.AddEvent(model.HubEvent{TenantID: u.TenantID, UserID: u.ID,
		Kind: kind, Target: u.Login, Detail: "cli"})
	fmt.Printf("учётка %s → %s\n", u.Login, status)
	return 0
}

func userList(db *store.Store, tenant string) int {
	if tenant == "" {
		tenant = db.DefaultTenantID()
	}
	users, err := db.ListUsers(tenant)
	if err != nil {
		fmt.Fprintf(os.Stderr, "список учёток: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ЛОГИН\tРОЛЬ\tСТАТУС\tСМЕНА ПАРОЛЯ\t2ФА\tПОСЛЕДНИЙ ВХОД")
	for _, u := range users {
		last := u.LastLoginAt
		if last == "" {
			last = "никогда"
		}
		must := "нет"
		if u.MustChange {
			must = "нужна"
		}
		totp := "нет"
		if u.TOTPEnabled {
			totp = "да"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", u.Login, u.Role, u.Status, must, totp, last)
	}
	w.Flush()
	return 0
}

// printTempPassword показывает пароль ОДИН раз (spec_18 §9.1).
//
// Ни в базу, ни в лог он не попадает: в users лежит только Argon2id-хэш.
// Закрыл терминал — остался только сброс.
func printTempPassword(login, tenant, role, pw string) {
	fmt.Printf(`
  Учётная запись создана.

    Клиент:   %s
    Логин:    %s
    Роль:     %s
    Пароль:   %s

  Пароль показан ОДИН РАЗ и нигде не сохранён. Передайте его клиенту;
  при первом входе система потребует задать собственный.

`, tenant, login, role, pw)
}

package main

import (
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"ledcastlicensed/internal/auth"
	"ledcastlicensed/internal/licensekey"
	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
)

// Административный CLI. Работает по БД напрямую и доступен только тому, у кого
// есть доступ к серверу, — тот же корень доверия, что и у восстановления
// доступа (§9.5): владелец SSH и так читает базу и держит ключ подписи, так
// что CLI не выдаёт ему ни грамма новых полномочий.
//
// До появления UI (T17.9) это единственный способ выпустить ключ; после —
// остаётся как аварийный путь и как то, чем пользуется runbook.

const adminUsage = `ledcast-licensed — лицензионный сервис ledcast (spec_17)

  serve                   запустить сервис (по умолчанию)
  client-add  -name …     завести клиента
  clients                 список клиентов
  mint        -client … -label …   выпустить лицензионный ключ
  licenses                список выпущенных ключей
  revoke      -key …      отозвать лицензию
  suspend     -key …      приостановить
  resume      -key …      возобновить

Вход в суперадминку (§9.2, §9.5):
  init                    задать пароль, выпустить TOTP и коды восстановления
  auth-status             настроен ли вход, сколько кодов осталось
  break-glass [-url …]    одноразовая ссылка сброса, если потеряно всё

Общие флаги подкоманд: -db <путь к licensed.db>
`

// runAdmin выполняет подкоманду. Возвращает false, если это не админская
// команда и нужно запускать сервис.
func runAdmin(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "serve":
		return false
	case "help", "-h", "--help":
		fmt.Print(adminUsage)
		os.Exit(0)
	}
	// Флаги сервиса начинаются с дефиса — значит подкоманды нет.
	if strings.HasPrefix(args[0], "-") {
		return false
	}

	cmd, rest := args[0], args[1:]
	var err error
	switch cmd {
	case "client-add":
		err = cmdClientAdd(rest)
	case "clients":
		err = cmdClients(rest)
	case "mint":
		err = cmdMint(rest)
	case "licenses":
		err = cmdLicenses(rest)
	case "revoke":
		err = cmdStatus(rest, model.StatusRevoked)
	case "suspend":
		err = cmdStatus(rest, model.StatusSuspended)
	case "resume":
		err = cmdStatus(rest, model.StatusActive)
	case "init":
		err = cmdInit(rest)
	case "auth-status":
		err = cmdAuthStatus(rest)
	case "break-glass":
		err = cmdBreakGlass(rest)
	case "hub-user":
		err = cmdHubUser(rest)
	default:
		fmt.Fprintf(os.Stderr, "неизвестная команда %q\n\n%s", cmd, adminUsage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
	return true
}

// openDB открывает базу по флагу -db.
func openDB(fs *flag.FlagSet, args []string) (*store.Store, error) {
	db := fs.String("db", "licensed.db", "путь к SQLite-базе лицензий")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return store.Open(*db)
}

func cmdClientAdd(args []string) error {
	fs := flag.NewFlagSet("client-add", flag.ExitOnError)
	name := fs.String("name", "", "название клиента (обязательно)")
	contact := fs.String("contact", "", "телефон/почта")
	note := fs.String("note", "", "заметка")
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	if strings.TrimSpace(*name) == "" {
		return errors.New("укажите -name")
	}
	c, err := st.CreateClient(strings.TrimSpace(*name), *contact, *note, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("клиент заведён: #%d %s\n", c.ID, c.Name)
	return nil
}

func cmdClients(args []string) error {
	fs := flag.NewFlagSet("clients", flag.ExitOnError)
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	list, err := st.ListClients()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("клиентов нет")
		return nil
	}
	// Идентификатор контура печатаем здесь, а не только в карточке: он нужен
	// при обновлении хаба (LEDCAST_SEED_TENANT_UID) и при выпуске NATS-кредов,
	// то есть ровно там, где веб-панель под рукой может и не быть.
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tКЛИЕНТ\tКОНТУР\tКОНТАКТ\tЗАВЕДЁН")
	for _, c := range list {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n",
			c.ID, c.Name, dash(c.TenantUID), dash(c.Contact), c.CreatedAt[:10])
	}
	return tw.Flush()
}

func cmdMint(args []string) error {
	fs := flag.NewFlagSet("mint", flag.ExitOnError)
	client := fs.String("client", "", "название клиента (обязательно, должен существовать)")
	label := fs.String("label", "", "метка экрана, напр. «ТРЦ Достык, фасад» (обязательно)")
	player := fs.String("player", "", "player_id, если известен; пусто = привязка при первой активации (§2.1)")
	until := fs.String("until", "", "действует до YYYY-MM-DD; пусто = бессрочная")
	enforce := fs.String("enforcement", model.EnforceFreeze, "freeze | blackout (§8)")
	note := fs.String("note", "", "заметка: номер договора, условия")
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	if strings.TrimSpace(*client) == "" || strings.TrimSpace(*label) == "" {
		return errors.New("укажите -client и -label")
	}
	if *enforce != model.EnforceFreeze && *enforce != model.EnforceBlackout {
		return fmt.Errorf("-enforcement должен быть %s или %s", model.EnforceFreeze, model.EnforceBlackout)
	}

	clients, err := st.ListClients()
	if err != nil {
		return err
	}
	var clientID int64
	for _, c := range clients {
		if strings.EqualFold(c.Name, strings.TrimSpace(*client)) {
			clientID = c.ID
			break
		}
	}
	if clientID == 0 {
		names := make([]string, 0, len(clients))
		for _, c := range clients {
			names = append(names, c.Name)
		}
		if len(names) == 0 {
			return fmt.Errorf("клиент %q не найден; заведите его: client-add -name %q", *client, *client)
		}
		return fmt.Errorf("клиент %q не найден; известны: %s", *client, strings.Join(names, ", "))
	}

	var expires string
	if *until != "" {
		d, err := time.Parse("2006-01-02", *until)
		if err != nil {
			return fmt.Errorf("-until: ожидается YYYY-MM-DD: %w", err)
		}
		// Конец указанного дня: «действует до 31 декабря» означает, что
		// 31 декабря лицензия ещё работает.
		expires = d.Add(24 * time.Hour).UTC().Format(time.RFC3339)
	}

	key, err := licensekey.New(nil)
	if err != nil {
		return err
	}
	now := time.Now()
	lic := model.License{
		Key: key, ClientID: clientID, Status: model.StatusActive, State: model.StateOK,
		Enforcement: *enforce, Label: strings.TrimSpace(*label),
		IssuedAt: now.UTC().Format(time.RFC3339), ExpiresAt: expires,
		BoundPlayer: strings.TrimSpace(*player), Note: *note,
	}
	if lic.BoundPlayer != "" {
		lic.BoundAt = lic.IssuedAt
	}
	if err := st.CreateLicense(lic, now); err != nil {
		return err
	}

	fmt.Println()
	fmt.Println("  ", key)
	fmt.Println()
	fmt.Printf("клиент:   %s\n", *client)
	fmt.Printf("экран:    %s\n", lic.Label)
	fmt.Printf("привязка: %s\n", orElse(lic.BoundPlayer, "при первой активации"))
	fmt.Printf("срок:     %s\n", orElse(*until, "бессрочная"))
	fmt.Printf("режим:    %s\n", lic.Enforcement)
	fmt.Println()
	fmt.Println("Впишите ключ в LEDCAST_LICENSE_KEY на экране (/etc/ledcast/hub.env).")
	return nil
}

func cmdLicenses(args []string) error {
	fs := flag.NewFlagSet("licenses", flag.ExitOnError)
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	list, err := st.ListLicenses()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("лицензий нет")
		return nil
	}
	clients, err := st.ListClients()
	if err != nil {
		return err
	}
	byID := map[int64]string{}
	for _, c := range clients {
		byID[c.ID] = c.Name
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "КЛЮЧ\tКЛИЕНТ\tЭКРАН\tСТАТУС\tСОСТОЯНИЕ\tПРИВЯЗКА\tСРОК")
	for _, l := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			l.Key, dash(byID[l.ClientID]), l.Label, l.Status, l.State,
			orElse(l.BoundPlayer, "—"), orElse(inclusiveExpiry(l.ExpiresAt), "бессрочная"))
	}
	return tw.Flush()
}

func cmdStatus(args []string, status string) error {
	fs := flag.NewFlagSet(status, flag.ExitOnError)
	key := fs.String("key", "", "лицензионный ключ (обязательно)")
	reason := fs.String("reason", "", "причина — попадёт в журнал")
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	norm, err := licensekey.Normalize(*key)
	if err != nil {
		return err
	}
	if err := st.SetLicenseStatus(norm, status, "cli", *reason, time.Now()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("лицензия %s не найдена", norm)
		}
		return err
	}
	fmt.Printf("%s → %s\n", norm, status)
	return nil
}

func dash(s string) string { return orElse(s, "—") }

func orElse(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// inclusiveExpiry показывает последний день, когда лицензия ещё работает.
//
// В базе expires_at хранится как ГРАНИЦА — момент, начиная с которого аренда
// уже не выдаётся (§6 сравнивает через !now.Before(exp)). Для «действует до
// 31 января» это 1 февраля 00:00. Показывать пользователю границу нельзя: он
// ввёл 31-е, а увидел бы 1-е и решил бы, что мы ошиблись на день.
//
// То же правило обязано действовать в UI (T17.9) — там оно повторяется.
func inclusiveExpiry(rfc string) string {
	if rfc == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return rfc
	}
	return t.Add(-time.Second).UTC().Format("2006-01-02")
}

// --- Учётки клиентов в хабе (spec_18 §11.4) ---
//
// Аварийный путь и первичный посев: UI требует пароля владельца и кода
// аутентификатора (§9.2), а на свежем сервере до первого входа их ещё нет.
// Работает изнутри контейнера — из сети этих команд не позвать.

func cmdHubUser(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, hubUserUsage)
		os.Exit(2)
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("hub-user "+sub, flag.ExitOnError)
	client := fs.Int64("client", 0, "id клиента (см. clients)")
	login := fs.String("login", "", "логин учётной записи")
	role := fs.String("role", model.RoleAdmin, "роль: admin | operator | viewer")
	st, err := openDB(fs, rest)
	if err != nil {
		return err
	}
	defer st.Close()
	now := time.Now()

	switch sub {
	case "add":
		if *client == 0 || *login == "" {
			return fmt.Errorf("нужны -client и -login")
		}
		if !model.ValidRole(*role) {
			return fmt.Errorf("неизвестная роль %q", *role)
		}
		c, err := st.GetClient(*client)
		if err != nil {
			return fmt.Errorf("клиент #%d не найден", *client)
		}
		pw, err := newTempPassword()
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		id, err := store.NewAccountID()
		if err != nil {
			return err
		}
		if _, err := st.CreateHubAccount(model.HubAccount{
			ID: id, ClientID: c.ID, Login: strings.ToLower(*login), Role: *role,
			Status: model.AccountActive, PwEpoch: 1, TempHash: hash,
		}, now); err != nil {
			return err
		}
		_ = st.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
			Kind: model.EventHubUserCreated, Actor: "cli", Detail: *login})
		printHubSecret(c.Name, *login, *role, pw)
		return nil

	case "reset":
		if *login == "" {
			return fmt.Errorf("нужен -login")
		}
		acc, err := findAccountByLogin(st, *login)
		if err != nil {
			return err
		}
		pw, err := newTempPassword()
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		if err := st.ResetHubAccountPassword(acc.ID, hash); err != nil {
			return err
		}
		_ = st.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
			Kind: model.EventHubUserReset, Actor: "cli", Detail: *login})
		c, _ := st.GetClient(acc.ClientID)
		printHubSecret(c.Name, acc.Login, acc.Role, pw)
		return nil

	case "disable", "enable":
		if *login == "" {
			return fmt.Errorf("нужен -login")
		}
		acc, err := findAccountByLogin(st, *login)
		if err != nil {
			return err
		}
		status := model.AccountDisabled
		if sub == "enable" {
			status = model.AccountActive
		}
		if err := st.SetHubAccountStatus(acc.ID, status); err != nil {
			return err
		}
		fmt.Printf("учётка %s → %s\n", acc.Login, status)
		return nil

	case "list":
		if *client == 0 {
			return fmt.Errorf("нужен -client")
		}
		accs, err := st.ListHubAccounts(*client)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ЛОГИН\tРОЛЬ\tСТАТУС\tЭПОХА\tЗАВЕДЕНА")
		for _, a := range accs {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", a.Login, a.Role, a.Status, a.PwEpoch, a.CreatedAt[:10])
		}
		return w.Flush()
	}
	fmt.Fprint(os.Stderr, hubUserUsage)
	os.Exit(2)
	return nil
}

func findAccountByLogin(st *store.Store, login string) (model.HubAccount, error) {
	clients, err := st.ListClients()
	if err != nil {
		return model.HubAccount{}, err
	}
	for _, c := range clients {
		accs, err := st.ListHubAccounts(c.ID)
		if err != nil {
			return model.HubAccount{}, err
		}
		for _, a := range accs {
			if a.Login == strings.ToLower(login) {
				return a, nil
			}
		}
	}
	return model.HubAccount{}, fmt.Errorf("учётка %q не найдена", login)
}

// newTempPassword — близнец одноимённой в internal/api/access.go: CLI живёт в
// package main, и тянуть ради одной функции экспорт из api не стоит.
func newTempPassword() (string, error) {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(alphabet[int(b)%32])
	}
	return sb.String(), nil
}

// printHubSecret показывает временный пароль ОДИН раз (§9.1).
func printHubSecret(client, login, role, pw string) {
	fmt.Printf(`
  Учётная запись для входа в хаб создана.

    Клиент:   %s
    Логин:    %s
    Роль:     %s
    Пароль:   %s

  Пароль показан ОДИН РАЗ и нигде не сохранён — в базе только Argon2id-хэш.
  Передайте его клиенту; при первом входе хаб потребует задать собственный.

`, client, login, role, pw)
}

const hubUserUsage = `ledcast-licensed hub-user <команда> [флаги]

  add      завести учётку клиенту и напечатать временный пароль (один раз)
  reset    выдать новый временный пароль
  disable  отключить учётку
  enable   включить обратно
  list     показать учётки клиента

Флаги: -db -client -login -role
`

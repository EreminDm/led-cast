package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"ledcastlicensed/internal/auth"
)

// Команды входа и восстановления (spec_17 §9.2, §9.5).
//
// Все они работают по базе напрямую и потому доступны только тому, у кого есть
// доступ к серверу. Это и есть корень доверия для восстановления: владелец SSH
// и так читает licensed.db и держит ключ подписи аренд, поэтому CLI не выдаёт
// ему новых полномочий — он лишь признаёт уже максимальные. Любая сетевая
// форма восстановления добавляла бы НОВУЮ поверхность атаки поверх этой.

// minPasswordLen — не «политика сложности», а нижняя граница здравого смысла.
// Argon2id закрывает перебор, длина закрывает угадывание.
const minPasswordLen = 12

// validatePassword — ЕДИНСТВЕННОЕ место, где живёт правило длины.
//
// Считаем руны, а не байты: в UTF-8 кириллическая буква занимает два байта,
// поэтому len("коротко") == 14 и байтовая проверка пропустила бы пароль из
// семи символов. Ровно это здесь и случилось, когда правило было продублировано
// в двух ветках ввода.
func validatePassword(pw string) error {
	if n := len([]rune(pw)); n < minPasswordLen {
		return fmt.Errorf("пароль из %d символов, нужно не меньше %d — это мастер-ключ ко всем лицензиям",
			n, minPasswordLen)
	}
	return nil
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	force := fs.Bool("force", false, "перезаписать уже настроенный вход")
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	has, err := st.HasCredentials()
	if err != nil {
		return err
	}
	if has && !*force {
		return errors.New("вход уже настроен; чтобы задать заново — init -force " +
			"(старый пароль, TOTP и коды перестанут работать)")
	}

	pw, err := readNewPassword()
	if err != nil {
		return err
	}
	svc := auth.New(st)
	reset, err := svc.Initialize(pw, time.Now())
	if err != nil {
		return err
	}
	printReset(reset, "Вход настроен.")
	return nil
}

func cmdBreakGlass(args []string) error {
	fs := flag.NewFlagSet("break-glass", flag.ExitOnError)
	base := fs.String("url", "", "базовый URL суперадминки, напр. https://<поддомен>.ledcast.kz")
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	has, err := st.HasCredentials()
	if err != nil {
		return err
	}
	if !has {
		return errors.New("вход ещё не настроен — используйте init")
	}

	svc := auth.New(st)
	tok, exp, err := svc.IssueBreakGlass(time.Now())
	if err != nil {
		return err
	}

	link := "/recover?t=" + tok
	if *base != "" {
		link = strings.TrimRight(*base, "/") + link
	}

	fmt.Println()
	fmt.Println("  ", link)
	fmt.Println()
	fmt.Printf("Действует до %s (%s).\n", exp.Local().Format("15:04:05"), auth.BreakGlassTTL)
	fmt.Println("Ссылка одноразовая. Открыв её, вы зададите новый пароль и получите")
	fmt.Println("новый TOTP-секрет и новый комплект кодов восстановления.")
	fmt.Println("Все активные сессии будут погашены.")
	if *base == "" {
		fmt.Println()
		fmt.Println("Подсказка: -url https://<поддомен>.ledcast.kz — и ссылку можно будет открыть как есть.")
	}
	return nil
}

func cmdAuthStatus(args []string) error {
	fs := flag.NewFlagSet("auth-status", flag.ExitOnError)
	st, err := openDB(fs, args)
	if err != nil {
		return err
	}
	defer st.Close()

	has, err := st.HasCredentials()
	if err != nil {
		return err
	}
	if !has {
		fmt.Println("вход: НЕ НАСТРОЕН (init)")
		return nil
	}
	creds, err := st.Credentials()
	if err != nil {
		return err
	}
	left, err := st.CountUnusedRecoveryCodes()
	if err != nil {
		return err
	}
	fmt.Println("вход:              настроен")
	fmt.Printf("обновлён:          %s\n", creds.UpdatedAt)
	fmt.Printf("коды восстановления: %d из 8 не использованы\n", left)
	if left == 0 {
		fmt.Println()
		fmt.Println("ВНИМАНИЕ: кодов не осталось. Потеряв телефон, вы попадёте")
		fmt.Println("сразу на уровень 2 восстановления (break-glass через SSH).")
	}
	return nil
}

// readNewPassword спрашивает пароль дважды, не отображая ввод.
func readNewPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		// Не терминал (пайп, CI): читаем строку как есть. Прятать нечего.
		sc := bufio.NewScanner(os.Stdin)
		if !sc.Scan() {
			return "", errors.New("пароль не прочитан")
		}
		pw := strings.TrimSpace(sc.Text())
		return pw, validatePassword(pw)
	}

	fmt.Print("Новый пароль: ")
	first, err := term.ReadPassword(fd)
	fmt.Println()
	if err != nil {
		return "", err
	}
	fmt.Print("Ещё раз:      ")
	second, err := term.ReadPassword(fd)
	fmt.Println()
	if err != nil {
		return "", err
	}
	if string(first) != string(second) {
		return "", errors.New("пароли не совпали")
	}
	pw := string(first)
	return pw, validatePassword(pw)
}

// printReset показывает то, что больше показано не будет.
func printReset(r auth.Reset, headline string) {
	fmt.Println()
	fmt.Println(headline)
	fmt.Println()
	fmt.Println("── Второй фактор ────────────────────────────────────────────")
	fmt.Println("Добавьте в аутентификатор (Google Authenticator, Aegis, 1Password)")
	fmt.Println("вручную, выбрав «ввести ключ». Секрет:")
	fmt.Println()
	fmt.Println("   ", auth.FormatSecret(r.TOTPSecret))
	fmt.Println()
	fmt.Println("Полная строка (алгоритм SHA1, 6 цифр, 30 с):")
	fmt.Println("   ", r.TOTPUri)
	fmt.Println()
	fmt.Println("QR не печатаем намеренно: чтобы его увидеть, секрет пришлось бы")
	fmt.Println("отдать стороннему генератору. Ручной ввод принимают все аутентификаторы.")
	fmt.Println()
	fmt.Println("── Коды восстановления ──────────────────────────────────────")
	fmt.Println("Каждый работает ОДИН раз, если телефон потерян, а пароль известен.")
	fmt.Println("Распечатайте и держите отдельно от ноутбука.")
	fmt.Println()
	for i, c := range r.RecoveryCodes {
		fmt.Printf("   %d. %s\n", i+1, c)
	}
	fmt.Println()
	fmt.Println("Больше это не покажется. Сохраните сейчас.")
	fmt.Println()
}

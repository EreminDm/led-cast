// Package licenselease — проверка подписанной аренды лицензии на стороне
// плеера (spec_17 §7.3).
//
// Здесь ТОЛЬКО проверка. Подписывать плеер не умеет и уметь не должен: код
// подписи живёт исключительно в лицензионном сервисе, вместе с приватным
// ключом (§10). Поэтому пакет намеренно не зеркалит серверный целиком — он
// вдвое меньше.
//
// Структура Lease продублирована, а не импортирована: hub/licensed — отдельный
// Go-модуль, и его internal-пакеты извне недоступны. Контракт связывают версия
// формата (V) и тесты; при расхождении подпись просто не сойдётся, что заметно
// сразу, а не когда-нибудь.
package licenselease

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Version — версия формата аренды. Незнакомая версия отвергается.
const Version = 1

// Режимы принуждения (§8).
const (
	EnforceFreeze   = "freeze"
	EnforceBlackout = "blackout"
)

// Lease — тело аренды. Поля обязаны совпадать с серверными по именам JSON.
type Lease struct {
	V           int    `json:"v"`
	LicenseKey  string `json:"licenseKey"`
	PlayerID    string `json:"playerId"`
	IssuedAt    string `json:"issuedAt"`
	ExpiresAt   string `json:"expiresAt"`
	Enforcement string `json:"enforcement"`
	Nonce       string `json:"nonce"`
}

var (
	// ErrBadSignature — подпись не сошлась.
	ErrBadSignature = errors.New("подпись аренды недействительна")
	// ErrExpired — аренда просрочена.
	ErrExpired = errors.New("аренда просрочена")
	// ErrMismatch — аренда выдана не этому экрану или не под этот ключ.
	ErrMismatch = errors.New("аренда выдана не этому экрану")
	// ErrNonce — эхо nonce не совпало: ответ не свежий.
	ErrNonce = errors.New("аренда не отвечает на этот запрос")
	// ErrVersion — незнакомая версия формата.
	ErrVersion = errors.New("незнакомая версия аренды")
)

// ParsePublicKeys разбирает доверенные публичные ключи из base64 через запятую.
//
// Их два — текущий и следующий, — чтобы ключ подписи можно было сменить, не
// окирпичив парк, который обновляется не одномоментно (§10).
func ParsePublicKeys(csv string) ([]ed25519.PublicKey, error) {
	var out []ed25519.PublicKey
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			return nil, fmt.Errorf("licenselease: ключ не base64: %w", err)
		}
		if len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("licenselease: ключ длиной %d, ожидалось %d",
				len(b), ed25519.PublicKeySize)
		}
		out = append(out, ed25519.PublicKey(b))
	}
	if len(out) == 0 {
		return nil, errors.New("licenselease: не задан ни один публичный ключ")
	}
	return out, nil
}

// Verify проверяет подпись над ПРИНЯТЫМИ байтами и разбирает аренду.
//
// raw обязан быть ровно тем, что пришло по сети (json.RawMessage), а не
// результатом повторной сериализации: подпись считается по конкретному
// представлению, и любое расхождение — порядок полей, пробелы, экранирование —
// ломает её на ровном месте.
func Verify(raw []byte, sigB64 string, pubs []ed25519.PublicKey) (Lease, error) {
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return Lease{}, fmt.Errorf("%w: подпись не base64", ErrBadSignature)
	}
	ok := false
	for _, p := range pubs {
		if ed25519.Verify(p, raw, sig) {
			ok = true
			break
		}
	}
	if !ok {
		return Lease{}, ErrBadSignature
	}
	var l Lease
	if err := json.Unmarshal(raw, &l); err != nil {
		return Lease{}, fmt.Errorf("licenselease: разбор: %w", err)
	}
	if l.V != Version {
		return Lease{}, fmt.Errorf("%w: %d", ErrVersion, l.V)
	}
	return l, nil
}

// CheckFresh — полная проверка только что полученной аренды (§7.3).
// Дополнительно к Check сверяет эхо nonce: это то, что отличает свежий ответ
// от переигранного в транспорте.
func (l Lease) CheckFresh(playerID, licenseKey, nonce string, now time.Time) error {
	if l.Nonce != nonce {
		return ErrNonce
	}
	return l.Check(playerID, licenseKey, now)
}

// Check проверяет принадлежность и срок.
//
// Вызывается и при получении, и потом при каждом применении плана: аренда живёт
// между перезапусками плеера и обязана перепроверяться по времени.
//
// Привязка идёт к playerID, а НЕ к instanceID: иначе перезапуск плеера в
// офлайне обнулял бы сохранённую аренду и морозил экран ровно тогда, когда он и
// так отрезан от сети.
func (l Lease) Check(playerID, licenseKey string, now time.Time) error {
	if l.PlayerID != playerID || l.LicenseKey != licenseKey {
		return ErrMismatch
	}
	exp, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return fmt.Errorf("licenselease: неразбираемый expiresAt %q: %w", l.ExpiresAt, err)
	}
	if !now.Before(exp) {
		return fmt.Errorf("%w: истекла %s", ErrExpired, l.ExpiresAt)
	}
	return nil
}

// Expiry — момент истечения; нулевое время, если поле не разбирается.
func (l Lease) Expiry() time.Time {
	t, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return time.Time{}
	}
	return t
}

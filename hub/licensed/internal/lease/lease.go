// Package lease — подписанная аренда лицензии (spec_17 §7).
//
// Аренда — это разрешение экрану применять новые планы, действующее до
// expiresAt. Подпись Ed25519 даёт два свойства сразу:
//
//   - офлайн-запас: связь с сервисом пропала, а аренда ещё жива → экран
//     продолжает работать (§2.3 — плеер обязан переживать обрыв);
//   - хаб не может выдать разрешение сам: приватный ключ живёт только здесь
//     (§10), хаб умеет лишь придержать чужую аренду, но не сочинить свою.
//
// Аренда привязана к playerId, а НЕ к instanceId (§7.3). Иначе перезапуск
// плеера в офлайне обнулял бы сохранённую аренду и морозил экран ровно тогда,
// когда он и так отрезан от сети. instanceId нужен серверу для детектора
// конфликтов (§6), клиенту для проверки он не нужен.
package lease

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Version — версия формата аренды. Плеер отвергает незнакомую версию.
const Version = 1

// Режимы принуждения (§8).
const (
	EnforceFreeze   = "freeze"   // не применять новые планы, играть старое
	EnforceBlackout = "blackout" // плюс уведомление поверх сцены
)

// Lease — тело аренды. Подписывается ровно в том байтовом виде, в каком
// уходит в сеть (см. Sign), поэтому порядок полей менять нельзя без смены
// Version: получатель проверяет подпись по принятым байтам, а не по
// повторной сериализации.
type Lease struct {
	V           int    `json:"v"`
	LicenseKey  string `json:"licenseKey"`
	PlayerID    string `json:"playerId"`
	IssuedAt    string `json:"issuedAt"`  // RFC3339 UTC
	ExpiresAt   string `json:"expiresAt"` // RFC3339 UTC
	Enforcement string `json:"enforcement"`
	Nonce       string `json:"nonce"` // эхо запроса — против переигрывания
}

// Signed — то, что уходит плееру: сырые байты аренды + подпись над ними.
type Signed struct {
	Raw json.RawMessage
	Sig string // base64 (std)
}

var (
	// ErrBadSignature — подпись не сошлась либо повреждена.
	ErrBadSignature = errors.New("подпись аренды недействительна")
	// ErrExpired — аренда просрочена.
	ErrExpired = errors.New("аренда просрочена")
	// ErrMismatch — аренда выдана не этому экрану или не под этот ключ.
	ErrMismatch = errors.New("аренда выдана не этому экрану")
	// ErrVersion — незнакомая версия формата.
	ErrVersion = errors.New("незнакомая версия аренды")
)

// --- Подписант (сторона лицензионного сервиса) ---

// Signer держит приватный ключ подписи. Существует ровно в одном месте — в
// томе лицензионного сервиса (§10).
type Signer struct {
	priv ed25519.PrivateKey
}

// LoadOrCreate читает ключ из path, а при его отсутствии генерирует новый и
// сохраняет с правами 0600.
//
// Потеря этого файла означает, что ни один экран в мире больше не получит
// аренду, — бэкап обязателен (§10, runbook §11.4).
func LoadOrCreate(path string) (*Signer, bool, error) {
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		s, err := parseKeyFile(path, b)
		return s, false, err
	case errors.Is(err, os.ErrNotExist):
		s, err := create(path)
		return s, true, err
	default:
		return nil, false, fmt.Errorf("lease: чтение ключа %s: %w", path, err)
	}
}

func create(path string) (*Signer, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("lease: генерация ключа: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("lease: каталог ключа: %w", err)
	}
	seed := priv.Seed()
	body := fmt.Sprintf(""+
		"# Ключ подписи аренд ledcast (spec_17 §10).\n"+
		"# НЕ КОММИТИТЬ. Бэкап обязателен: без этого файла ни один экран\n"+
		"# больше не получит аренду.\n"+
		"# public: %s\n"+
		"%s\n",
		base64.StdEncoding.EncodeToString(pub),
		base64.StdEncoding.EncodeToString(seed))

	// O_EXCL: если файл возник между ReadFile и записью (гонка двух стартов) —
	// упасть, а не затереть уже используемый ключ.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lease: создание ключа: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(body); err != nil {
		return nil, fmt.Errorf("lease: запись ключа: %w", err)
	}
	return &Signer{priv: priv}, nil
}

func parseKeyFile(path string, b []byte) (*Signer, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	// Приватный ключ, доступный группе или миру, — это уже не приватный ключ.
	if mode := st.Mode().Perm(); mode&0o077 != 0 {
		return nil, fmt.Errorf("lease: небезопасные права %04o на %s, нужно 0600", mode, path)
	}
	var seedB64 string
	for _, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		seedB64 = ln
	}
	if seedB64 == "" {
		return nil, fmt.Errorf("lease: в %s нет ключа", path)
	}
	seed, err := base64.StdEncoding.DecodeString(seedB64)
	if err != nil {
		return nil, fmt.Errorf("lease: ключ в %s не base64: %w", path, err)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("lease: ключ в %s длиной %d, ожидалось %d", path, len(seed), ed25519.SeedSize)
	}
	return &Signer{priv: ed25519.NewKeyFromSeed(seed)}, nil
}

// PublicKey возвращает публичную половину.
func (s *Signer) PublicKey() ed25519.PublicKey {
	return s.priv.Public().(ed25519.PublicKey)
}

// PublicKeyBase64 — публичный ключ в виде, который вшивается в плеер
// (-ldflags -X) и печатается в лог при первом старте.
func (s *Signer) PublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(s.PublicKey())
}

// Sign сериализует аренду и подписывает ИМЕННО ЭТИ байты.
//
// Возвращаются сырые байты, а не структура: получатель обязан проверять
// подпись по принятому представлению (json.RawMessage), не пересобирая JSON.
// Иначе любое расхождение в сериализации — порядок полей, экранирование,
// пробелы — ломает подпись на ровном месте.
func (s *Signer) Sign(l Lease) (Signed, error) {
	raw, err := json.Marshal(l)
	if err != nil {
		return Signed{}, fmt.Errorf("lease: сериализация: %w", err)
	}
	sig := ed25519.Sign(s.priv, raw)
	return Signed{Raw: raw, Sig: base64.StdEncoding.EncodeToString(sig)}, nil
}

// Issue собирает и подписывает аренду со сроком ttl от now.
func (s *Signer) Issue(key, playerID, enforcement, nonce string, now time.Time, ttl time.Duration) (Signed, Lease, error) {
	l := Lease{
		V:           Version,
		LicenseKey:  key,
		PlayerID:    playerID,
		IssuedAt:    now.UTC().Format(time.RFC3339),
		ExpiresAt:   now.UTC().Add(ttl).Format(time.RFC3339),
		Enforcement: enforcement,
		Nonce:       nonce,
	}
	sg, err := s.Sign(l)
	return sg, l, err
}

// --- Проверка (сторона плеера) ---

// ParsePublicKeys разбирает список публичных ключей из base64, разделённых
// запятой. Их два — текущий и следующий, — чтобы ключ можно было сменить, не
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
			return nil, fmt.Errorf("lease: публичный ключ не base64: %w", err)
		}
		if len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("lease: публичный ключ длиной %d, ожидалось %d", len(b), ed25519.PublicKeySize)
		}
		out = append(out, ed25519.PublicKey(b))
	}
	if len(out) == 0 {
		return nil, errors.New("lease: не задан ни один публичный ключ")
	}
	return out, nil
}

// Verify проверяет подпись над принятыми байтами и разбирает аренду.
// Срок и принадлежность здесь НЕ проверяются — для этого Check.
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
		return Lease{}, fmt.Errorf("lease: разбор: %w", err)
	}
	if l.V != Version {
		return Lease{}, fmt.Errorf("%w: %d", ErrVersion, l.V)
	}
	return l, nil
}

// Check проверяет, что аренда действует для данного экрана и ключа на момент
// now. Вызывается и сразу после Verify, и потом при каждом применении плана —
// аренда живёт между перезапусками и обязана перепроверяться по времени.
func (l Lease) Check(playerID, licenseKey string, now time.Time) error {
	if l.PlayerID != playerID || l.LicenseKey != licenseKey {
		return ErrMismatch
	}
	exp, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return fmt.Errorf("lease: неразбираемый expiresAt %q: %w", l.ExpiresAt, err)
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

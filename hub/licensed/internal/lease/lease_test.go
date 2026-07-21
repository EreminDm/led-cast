package lease

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newSigner(t *testing.T) (*Signer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lease-key.ed25519")
	s, created, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if !created {
		t.Fatal("первый вызов обязан создать ключ")
	}
	return s, path
}

func TestLoadOrCreateIsStable(t *testing.T) {
	s1, path := newSigner(t)

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Fatalf("права %04o, ожидалось 0600", mode)
	}

	s2, created, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("повторный LoadOrCreate: %v", err)
	}
	if created {
		t.Fatal("второй вызов не должен создавать ключ заново")
	}
	if s1.PublicKeyBase64() != s2.PublicKeyBase64() {
		t.Fatal("ключ не пережил перезагрузку — парк остался бы без аренд")
	}
}

func TestLoadRejectsLoosePermissions(t *testing.T) {
	_, path := newSigner(t)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreate(path); err == nil {
		t.Fatal("ключ, читаемый миром, должен быть отвергнут")
	}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	s, _ := newSigner(t)
	pubs := []ed25519.PublicKey{s.PublicKey()}

	now := time.Date(2026, 7, 21, 10, 0, 0, 0, time.UTC)
	sg, issued, err := s.Issue("LC-AAAAA-BBBBB-CCCCC", "screen-r19f", EnforceFreeze, "nonce-1", now, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	got, err := Verify(sg.Raw, sg.Sig, pubs)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != issued {
		t.Fatalf("аренда изменилась при обходе: %+v vs %+v", got, issued)
	}
	if err := got.Check("screen-r19f", "LC-AAAAA-BBBBB-CCCCC", now); err != nil {
		t.Fatalf("Check в момент выдачи: %v", err)
	}
	if want := now.Add(7 * 24 * time.Hour); !got.Expiry().Equal(want) {
		t.Fatalf("Expiry = %v, ждали %v", got.Expiry(), want)
	}
}

// Подпись обязана считаться по ПРИНЯТЫМ байтам. Этот тест фиксирует, что
// пересборка JSON на стороне получателя ломает проверку — то есть что плеер
// обязан хранить json.RawMessage, а не перемаршаливать структуру.
func TestSignatureIsOverExactBytes(t *testing.T) {
	s, _ := newSigner(t)
	pubs := []ed25519.PublicKey{s.PublicKey()}

	sg, _, err := s.Issue("LC-K", "p1", EnforceFreeze, "n", time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(sg.Raw, sg.Sig, pubs); err != nil {
		t.Fatalf("исходные байты: %v", err)
	}

	// Семантически идентичный, но иначе оформленный JSON.
	var reindented map[string]any
	if err := json.Unmarshal(sg.Raw, &reindented); err != nil {
		t.Fatal(err)
	}
	spaced, err := json.MarshalIndent(reindented, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(spaced, sg.Sig, pubs); err == nil {
		t.Fatal("переформатированный JSON прошёл проверку — подпись не привязана к байтам")
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	s, _ := newSigner(t)
	pubs := []ed25519.PublicKey{s.PublicKey()}
	now := time.Now()

	sg, _, err := s.Issue("LC-K", "screen-a", EnforceFreeze, "n", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("подменённое тело", func(t *testing.T) {
		bad := strings.Replace(string(sg.Raw), `"screen-a"`, `"screen-b"`, 1)
		if bad == string(sg.Raw) {
			t.Fatal("подмена не сработала")
		}
		if _, err := Verify([]byte(bad), sg.Sig, pubs); err == nil {
			t.Fatal("подменённая аренда принята")
		}
	})

	t.Run("испорченная подпись", func(t *testing.T) {
		raw, _ := base64.StdEncoding.DecodeString(sg.Sig)
		raw[0] ^= 0xFF
		if _, err := Verify(sg.Raw, base64.StdEncoding.EncodeToString(raw), pubs); err == nil {
			t.Fatal("испорченная подпись принята")
		}
	})

	t.Run("подпись не base64", func(t *testing.T) {
		if _, err := Verify(sg.Raw, "!!!не base64!!!", pubs); err == nil {
			t.Fatal("мусор вместо подписи принят")
		}
	})

	t.Run("чужой ключ", func(t *testing.T) {
		other, _ := newSigner(t)
		if _, err := Verify(sg.Raw, sg.Sig, []ed25519.PublicKey{other.PublicKey()}); err == nil {
			t.Fatal("аренда, подписанная чужим ключом, принята")
		}
	})
}

// Ключ ротируется парой (текущий + следующий): парк обновляется не
// одномоментно, и в момент смены обе подписи обязаны приниматься (§10).
func TestVerifyAcceptsAnyTrustedKey(t *testing.T) {
	oldS, _ := newSigner(t)
	newS, _ := newSigner(t)
	trusted := []ed25519.PublicKey{oldS.PublicKey(), newS.PublicKey()}

	for name, s := range map[string]*Signer{"старый": oldS, "новый": newS} {
		sg, _, err := s.Issue("LC-K", "p1", EnforceFreeze, "n", time.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Verify(sg.Raw, sg.Sig, trusted); err != nil {
			t.Errorf("%s ключ отвергнут: %v", name, err)
		}
	}
}

func TestCheck(t *testing.T) {
	s, _ := newSigner(t)
	now := time.Date(2026, 7, 21, 10, 0, 0, 0, time.UTC)
	_, l, err := s.Issue("LC-K", "screen-a", EnforceFreeze, "n", now, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("чужой экран", func(t *testing.T) {
		if err := l.Check("screen-b", "LC-K", now); err != ErrMismatch {
			t.Fatalf("ждали ErrMismatch, получили %v", err)
		}
	})
	t.Run("чужой ключ", func(t *testing.T) {
		if err := l.Check("screen-a", "LC-OTHER", now); err != ErrMismatch {
			t.Fatalf("ждали ErrMismatch, получили %v", err)
		}
	})
	t.Run("в пределах срока", func(t *testing.T) {
		if err := l.Check("screen-a", "LC-K", now.Add(6*24*time.Hour)); err != nil {
			t.Fatalf("на 6-е сутки аренда должна действовать: %v", err)
		}
	})
	t.Run("ровно в момент истечения", func(t *testing.T) {
		// Граница закрыта: expiresAt уже НЕ действует.
		if err := l.Check("screen-a", "LC-K", now.Add(7*24*time.Hour)); err == nil {
			t.Fatal("в момент истечения аренда не должна действовать")
		}
	})
	t.Run("после истечения", func(t *testing.T) {
		err := l.Check("screen-a", "LC-K", now.Add(8*24*time.Hour))
		if err == nil || !strings.Contains(err.Error(), "просрочена") {
			t.Fatalf("ждали ErrExpired, получили %v", err)
		}
	})
}

func TestVerifyRejectsUnknownVersion(t *testing.T) {
	s, _ := newSigner(t)
	pubs := []ed25519.PublicKey{s.PublicKey()}

	future := Lease{V: Version + 1, LicenseKey: "LC-K", PlayerID: "p1",
		IssuedAt: time.Now().UTC().Format(time.RFC3339), ExpiresAt: time.Now().UTC().Format(time.RFC3339)}
	sg, err := s.Sign(future)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(sg.Raw, sg.Sig, pubs); err == nil {
		t.Fatal("аренда незнакомой версии принята")
	}
}

func TestParsePublicKeys(t *testing.T) {
	s1, _ := newSigner(t)
	s2, _ := newSigner(t)

	got, err := ParsePublicKeys(s1.PublicKeyBase64() + " , " + s2.PublicKeyBase64())
	if err != nil {
		t.Fatalf("ParsePublicKeys: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("разобрано %d ключей, ждали 2", len(got))
	}

	for name, in := range map[string]string{
		"пусто":          "",
		"только запятые": " , , ",
		"не base64":      "!!!",
		"короткий":       base64.StdEncoding.EncodeToString([]byte("слишком коротко")),
	} {
		if _, err := ParsePublicKeys(in); err == nil {
			t.Errorf("%s: %q принято, а не должно", name, in)
		}
	}
}

package store

import (
	"database/sql"
	"time"
)

// LicenseLease — сохранённая аренда лицензии (spec_17 §11.3). Singleton-строка.
type LicenseLease struct {
	Raw         string // байты аренды КАК ПРИШЛИ: подпись считается по ним
	Sig         string // base64 Ed25519
	LicenseKey  string
	ExpiresAt   string
	Enforcement string
	UpdatedAt   string
}

// GetLicenseLease читает сохранённую аренду; ok=false, если её ещё нет.
func (s *Store) GetLicenseLease() (LicenseLease, bool, error) {
	var l LicenseLease
	err := s.db.QueryRow(`SELECT raw, sig, license_key, expires_at, enforcement, updated_at
		FROM license_lease WHERE id = 1`).
		Scan(&l.Raw, &l.Sig, &l.LicenseKey, &l.ExpiresAt, &l.Enforcement, &l.UpdatedAt)
	if err == sql.ErrNoRows {
		return LicenseLease{}, false, nil
	}
	if err != nil {
		return LicenseLease{}, false, err
	}
	return l, true, nil
}

// SaveLicenseLease сохраняет аренду (upsert singleton id=1).
func (s *Store) SaveLicenseLease(l LicenseLease) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`INSERT INTO license_lease
		(id, raw, sig, license_key, expires_at, enforcement, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			raw=excluded.raw, sig=excluded.sig, license_key=excluded.license_key,
			expires_at=excluded.expires_at, enforcement=excluded.enforcement,
			updated_at=excluded.updated_at`,
		l.Raw, l.Sig, l.LicenseKey, l.ExpiresAt, l.Enforcement, now)
	return err
}

// ClearLicenseLease удаляет аренду. Вызывается, когда сервис ответил явным
// отказом: держать протухшее разрешение после «нет» незачем.
func (s *Store) ClearLicenseLease() error {
	_, err := s.db.Exec(`DELETE FROM license_lease WHERE id = 1`)
	return err
}

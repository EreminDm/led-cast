// Package playerapi — HTTP-клиент hub к плееру. Hub управляет плеерами ТОЛЬКО
// через удалённые API плеера (spec_2/3/4); напрямую плееры к hub не ходят.
// Пакет зеркалит JSON-контракт плеера (а не импортирует его internal-пакеты —
// это отдельный модуль, и так связь честно декуплена по HTTP).
package playerapi

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Client — тонкий клиент к одному плееру.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New создаёт клиент с разумным таймаутом.
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: baseURL,
		Token:   token,
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

// Ping проверяет доступность плеера через GET /api/health (открытый эндпоинт).
func (c *Client) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	return nil
}

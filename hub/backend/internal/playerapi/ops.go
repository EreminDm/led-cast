package playerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// do выполняет JSON-запрос к плееру: маршалит body, ставит auth, разбирает out.
// Ненулевой статус → *HTTPError с разобранным машинным кодом.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return parseHTTPError(resp)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// parseHTTPError читает тело ответа (≤8 КБ) и заполняет *HTTPError,
// пытаясь разобрать JSON с полями error/code/missingAssets.
func parseHTTPError(resp *http.Response) *HTTPError {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	e := &HTTPError{Status: resp.StatusCode, Body: string(raw)}
	var parsed struct {
		Error         string   `json:"error"`
		Code          string   `json:"code"`
		MissingAssets []string `json:"missingAssets"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		e.Code = parsed.Code
		e.Message = parsed.Error
		e.MissingAssets = parsed.MissingAssets
	}
	return e
}

// GetZones — GET /api/zones плеера (spec_4).
func (c *Client) GetZones(ctx context.Context) ([]ZoneDTO, error) {
	var zones []ZoneDTO
	if err := c.do(ctx, http.MethodGet, "/api/zones", nil, &zones); err != nil {
		return nil, err
	}
	return zones, nil
}

// AdZoneID возвращает id зоны kind=="ad" (для активации собранного плейлиста).
func (c *Client) AdZoneID(ctx context.Context) (string, error) {
	zones, err := c.GetZones(ctx)
	if err != nil {
		return "", err
	}
	for _, z := range zones {
		if z.Kind == "ad" {
			return z.ZoneID, nil
		}
	}
	return "", fmt.Errorf("no ad zone on player")
}

// PutPlaylist — PUT /api/playlists/{id} плеера (spec_2).
func (c *Client) PutPlaylist(ctx context.Context, pl PlaylistDTO) error {
	return c.do(ctx, http.MethodPut, "/api/playlists/"+pl.ID, pl, nil)
}

// ActivateZone — POST /api/zones/{id}/activate плеера (spec_4). Может вернуть
// *HTTPError с Code=="MISSING_ASSETS".
func (c *Client) ActivateZone(ctx context.Context, zoneID, playlistID string) error {
	return c.do(ctx, http.MethodPost, "/api/zones/"+zoneID+"/activate",
		map[string]string{"playlistId": playlistID}, nil)
}

// --- push медиа (spec_3) ---

// PushAsset заливает файл на плеер торрент-подобной передачей (announce push →
// чанки → sha256 → ingest) и возвращает assetId, назначенный плеером.
func (c *Client) PushAsset(ctx context.Context, filePath, name, sha string, size int64, kind string) (string, error) {
	const chunkSize int64 = 8 << 20
	tid, err := c.announcePush(ctx, name, sha, size, chunkSize, kind)
	if err != nil {
		return "", fmt.Errorf("announce: %w", err)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Чанки строго выровнены по chunkSize (плеер собирает по offset = idx*chunkSize).
	for offset, idx := int64(0), 0; offset < size; idx++ {
		n := chunkSize
		if rem := size - offset; rem < n {
			n = rem
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(f, buf); err != nil {
			return "", fmt.Errorf("read chunk %d: %w", idx, err)
		}
		if err := c.putChunk(ctx, tid, idx, buf); err != nil {
			return "", fmt.Errorf("put chunk %d: %w", idx, err)
		}
		offset += n
	}

	// Плеер верифицирует sha256 и ингестит асинхронно — ждём ready.
	return c.waitReady(ctx, tid)
}

// announcePush открывает transfer на плеере (POST /api/transfers) и возвращает transferId.
func (c *Client) announcePush(ctx context.Context, name, sha string, size, chunkSize int64, kind string) (string, error) {
	body := map[string]any{"name": name, "size": size, "sha256": sha, "chunkSize": chunkSize, "kind": kind}
	var t TransferDTO
	if err := c.do(ctx, http.MethodPost, "/api/transfers", body, &t); err != nil {
		return "", err
	}
	if t.TransferID == "" {
		return "", fmt.Errorf("empty transferId in announce response")
	}
	return t.TransferID, nil
}

// putChunk загружает один чанк данных (PUT /api/transfers/{id}/chunks/{idx}).
func (c *Client) putChunk(ctx context.Context, transferID string, idx int, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		fmt.Sprintf("%s/api/transfers/%s/chunks/%d", c.BaseURL, transferID, idx), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return parseHTTPError(resp)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

// getTransfer запрашивает текущее состояние transfer'а (GET /api/transfers/{id}).
func (c *Client) getTransfer(ctx context.Context, transferID string) (TransferDTO, error) {
	var t TransferDTO
	err := c.do(ctx, http.MethodGet, "/api/transfers/"+transferID, nil, &t)
	return t, err
}

// waitReady опрашивает передачу до статуса ready (→ assetId) или failed/canceled.
func (c *Client) waitReady(ctx context.Context, transferID string) (string, error) {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		t, err := c.getTransfer(ctx, transferID)
		if err != nil {
			return "", err
		}
		switch t.Status {
		case "ready":
			if t.AssetID == "" {
				return "", fmt.Errorf("transfer ready but no assetId")
			}
			return t.AssetID, nil
		case "failed", "canceled":
			return "", fmt.Errorf("transfer %s: %s", t.Status, t.Reason)
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("transfer %s timed out (last status %q)", transferID, t.Status)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

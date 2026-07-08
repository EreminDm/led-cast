// Package ws — WebSocket-хаб (§2, §6.2). Server → Renderer команды, Renderer → Server статус.
package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"ledcast/internal/model"
)

const (
	sendBuffer   = 32
	writeTimeout = 5 * time.Second
)

// Scene — источник истины, который хаб отдаёт renderer'у (реализует state.State).
type Scene interface {
	Composition() model.Composition
	ZonePlaylists() map[string]model.Playlist
}

// Hub держит множество подключённых клиентов и рассылает команды.
type Hub struct {
	scene Scene
	log   *slog.Logger

	mu      sync.RWMutex
	clients map[*client]struct{}

	statusMu sync.Mutex
	status   RendererStatus
}

// ZoneStat — последний статус зоны (Renderer → Server).
type ZoneStat struct {
	PlayingAssetID string `json:"playingAssetId"`
	OK             bool   `json:"ok"`
}

// RendererStatus — агрегированный статус для admin (§6.2, §11).
type RendererStatus struct {
	Clients       int                 `json:"clients"`
	LastHeartbeat int64               `json:"lastHeartbeat"` // unix ms, 0 = не было
	Zones         map[string]ZoneStat `json:"zones"`
	Errors        []string            `json:"errors"` // последние сообщения об ошибках
}

// NewHub создаёт хаб поверх источника истины (Scene).
func NewHub(scene Scene, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{
		scene:   scene,
		log:     log,
		clients: make(map[*client]struct{}),
		status:  RendererStatus{Zones: map[string]ZoneStat{}, Errors: []string{}},
	}
}

// Status возвращает снимок статуса рендерера для admin.
func (h *Hub) Status() RendererStatus {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	h.mu.RLock()
	clients := len(h.clients)
	h.mu.RUnlock()

	zones := make(map[string]ZoneStat, len(h.status.Zones))
	for k, v := range h.status.Zones {
		zones[k] = v
	}
	errs := make([]string, len(h.status.Errors)) // non-nil → JSON [] а не null
	copy(errs, h.status.Errors)
	return RendererStatus{
		Clients:       clients,
		LastHeartbeat: h.status.LastHeartbeat,
		Zones:         zones,
		Errors:        errs,
	}
}

// client — одно WS-подключение (renderer/admin).
type client struct {
	conn *websocket.Conn
	send chan []byte
}

// Handler — http.HandlerFunc для эндпоинта /ws.
func (h *Hub) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			// renderer и admin ходят с других origin'ов (LAN); проверка origin — на уровне сети/токена.
			InsecureSkipVerify: true,
		})
		if err != nil {
			h.log.Warn("ws accept failed", "err", err)
			return
		}
		conn.SetReadLimit(1 << 20) // 1 MiB на сообщение

		c := &client{conn: conn, send: make(chan []byte, sendBuffer)}
		h.add(c)
		defer h.remove(c)

		ctx := r.Context()
		go h.writeLoop(ctx, c)
		h.readLoop(ctx, c)

		conn.Close(websocket.StatusNormalClosure, "")
	}
}

// Broadcast рассылает команду всем подключённым клиентам.
func (h *Hub) Broadcast(typ string, target *string, payload any) {
	msg, err := encode(typ, target, payload)
	if err != nil {
		h.log.Error("ws encode failed", "type", typ, "err", err)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		h.deliver(c, msg)
	}
}

// SendZonePlaylist рассылает обновлённый плейлист зоны всем клиентам (§6.2 setZonePlaylist).
func (h *Hub) SendZonePlaylist(zoneID string, pl model.Playlist) {
	zid := zoneID
	h.Broadcast(CmdSetZonePlaylist, &zid, setZonePlaylistPayload{ZoneID: zoneID, Playlist: pl})
}

// ReloadZone рассылает команду хард-перезагрузки iframe зоны (§6.2 reloadZone, §12).
func (h *Hub) ReloadZone(zoneID string) {
	zid := zoneID
	h.Broadcast(CmdReloadZone, &zid, map[string]string{"zoneId": zoneID})
}

// PushScene рассылает всем клиентам полное состояние: setComposition + плейлисты зон.
// Используется планировщиком при смене активной композиции (§8).
func (h *Hub) PushScene() {
	h.Broadcast(CmdSetComposition, nil, h.scene.Composition())
	for zoneID, pl := range h.scene.ZonePlaylists() {
		h.SendZonePlaylist(zoneID, pl)
	}
}

// ShowLayer рассылает команду показать слой (§6.2 showLayer).
func (h *Hub) ShowLayer(layerID string, t model.Transition) {
	id := layerID
	h.Broadcast(CmdShowLayer, &id, layerVisPayload{LayerID: layerID, Transition: t})
}

// HideLayer рассылает команду скрыть слой (§6.2 hideLayer).
func (h *Hub) HideLayer(layerID string, t model.Transition) {
	id := layerID
	h.Broadcast(CmdHideLayer, &id, layerVisPayload{LayerID: layerID, Transition: t})
}

// PatchLayer рассылает живой патч слоя (§6.2 patchLayer).
func (h *Hub) PatchLayer(layerID string, opacity *float64, source *string) {
	id := layerID
	h.Broadcast(CmdPatchLayer, &id, patchLayerPayload{LayerID: layerID, Opacity: opacity, Source: source})
}

// deliver кладёт сообщение в очередь клиента; при переполнении — дропаем (медленный клиент).
func (h *Hub) deliver(c *client, msg []byte) {
	select {
	case c.send <- msg:
	default:
		h.log.Warn("ws client send buffer full, dropping message")
	}
}

func (h *Hub) add(c *client) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	n := len(h.clients)
	h.mu.Unlock()
	h.log.Info("ws client connected", "clients", n)
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
	n := len(h.clients)
	h.mu.Unlock()
	h.log.Info("ws client disconnected", "clients", n)
}

func (h *Hub) writeLoop(ctx context.Context, c *client) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-c.send:
			if !ok {
				return
			}
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				h.log.Warn("ws write failed", "err", err)
				return
			}
		}
	}
}

func (h *Hub) readLoop(ctx context.Context, c *client) {
	for {
		typ, data, err := c.conn.Read(ctx)
		if err != nil {
			return // нормальное закрытие или обрыв
		}
		if typ != websocket.MessageText {
			continue
		}
		var env Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			h.log.Warn("ws bad envelope", "err", err)
			continue
		}
		h.handle(c, env)
	}
}

// handle обрабатывает входящее сообщение Renderer → Server (§6.2).
func (h *Hub) handle(c *client, env Envelope) {
	switch env.Type {
	case MsgHello:
		// На hello отвечаем полным состоянием (§6.2): композиция + плейлисты зон.
		h.log.Info("ws hello", "payload", string(env.Payload))
		if msg, err := encode(CmdSetComposition, nil, h.scene.Composition()); err == nil {
			h.deliver(c, msg)
		}
		for zoneID, pl := range h.scene.ZonePlaylists() {
			zid := zoneID
			if msg, err := encode(CmdSetZonePlaylist, &zid, setZonePlaylistPayload{ZoneID: zoneID, Playlist: pl}); err == nil {
				h.deliver(c, msg)
			}
		}
	case MsgHeartbeat:
		// Лайвнесс renderer'а; watchdog (M7) будет следить за паузами.
		h.statusMu.Lock()
		h.status.LastHeartbeat = time.Now().UnixMilli()
		h.statusMu.Unlock()
	case MsgZoneStatus:
		var p struct {
			ZoneID         string `json:"zoneId"`
			PlayingAssetID string `json:"playingAssetId"`
			OK             bool   `json:"ok"`
		}
		if json.Unmarshal(env.Payload, &p) == nil && p.ZoneID != "" {
			h.statusMu.Lock()
			h.status.Zones[p.ZoneID] = ZoneStat{PlayingAssetID: p.PlayingAssetID, OK: p.OK}
			h.statusMu.Unlock()
		}
	case MsgError:
		h.log.Warn("ws renderer error", "payload", string(env.Payload))
		var p struct {
			ZoneID  string `json:"zoneId"`
			Message string `json:"message"`
		}
		if json.Unmarshal(env.Payload, &p) == nil {
			msg := p.Message
			if p.ZoneID != "" {
				msg = "[" + p.ZoneID + "] " + msg
			}
			h.statusMu.Lock()
			h.status.Errors = append(h.status.Errors, msg)
			if len(h.status.Errors) > 20 {
				h.status.Errors = h.status.Errors[len(h.status.Errors)-20:]
			}
			h.statusMu.Unlock()
		}
	default:
		h.log.Warn("ws unknown message type", "type", env.Type)
	}
}

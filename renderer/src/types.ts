// Доменные типы — зеркало backend (§4.1) и WS-протокол (§6.2).
// Контракт: не отклоняться без обновления спеки.

export interface Size {
  w: number;
  h: number;
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export type ZoneKind = "info" | "social" | "ad";

export interface Zone {
  id: string;
  kind: ZoneKind;
  rect: Rect;
  playlist: string;
}

export type LayerKind = "fullscreen" | "ad_overlay";

export interface Transition {
  kind: "cut" | "fade" | "slide";
  durMs: number;
}

export interface Layer {
  id: string;
  kind: LayerKind;
  z: number;
  target: string; // "" = весь экран | zone_id
  source: string; // asset_id | "" (translucent)
  opacity: number;
  visible: boolean;
  enter: Transition;
  exit: Transition;
}

export interface Composition {
  id: string;
  name: string;
  canvas: Size;
  zones: Zone[];
  layers: Layer[];
}

export interface PlaylistItem {
  assetId: string;
  durSec: number;
  fit: "cover" | "contain";
  overlay?: string; // asset_id альфа-оверлея, "" = нет
  overlayTarget?: "ad_overlay" | "fullscreen";
}

export interface Playlist {
  id: string;
  items: PlaylistItem[];
  loop: boolean;
}

export type AssetKind = "video" | "image" | "alpha_video" | "widget";

export interface Asset {
  id: string;
  kind: AssetKind;
  path: string;
  thumb: string;
  width: number;
  height: number;
  durationS: number;
  widgetUrl: string;
  createdAt: string;
}

// --- WS-протокол (§6.2) ---

// Конверт сообщения.
export interface WsEnvelope<T = unknown> {
  type: string;
  target: string | null;
  payload: T;
}

// Server → Renderer (команды).
export type ServerCommand =
  | { type: "setComposition"; target: null; payload: Composition }
  | { type: "setZonePlaylist"; target: string; payload: { zoneId: string; playlist: Playlist } }
  | { type: "preload"; target: string; payload: { assetId: string; url: string } }
  | { type: "swapZone"; target: string; payload: { zoneId: string; assetId: string } }
  | { type: "showLayer"; target: string; payload: { layerId: string; transition: Transition } }
  | { type: "hideLayer"; target: string; payload: { layerId: string; transition: Transition } }
  | { type: "patchLayer"; target: string; payload: { layerId: string; opacity?: number; source?: string } }
  | { type: "reloadZone"; target: string; payload: { zoneId: string } };

// Renderer → Server (статус).
export type RendererMessage =
  | { type: "hello"; target: null; payload: { rendererVersion: string; canvas: Size } }
  | { type: "heartbeat"; target: null; payload: { ts: number; fps?: number; mem?: number } }
  | { type: "zoneStatus"; target: null; payload: { zoneId: string; playingAssetId: string; ok: boolean } }
  | { type: "error"; target: null; payload: { zoneId?: string; message: string } };

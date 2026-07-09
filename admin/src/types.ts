// Доменные типы — зеркало backend (§4.1).
export type ZoneKind = "info" | "social" | "ad";
export type LayerKind = "fullscreen" | "ad_overlay";
export type AssetKind = "video" | "image" | "alpha_video" | "widget";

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
export interface Transition {
  kind: string;
  durMs: number;
}
export interface Zone {
  id: string;
  kind: ZoneKind;
  rect: Rect;
  playlist: string;
}
export interface Layer {
  id: string;
  kind: LayerKind;
  z: number;
  target: string;
  source: string;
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
  // Рекламная атрибуция слота (spec_5).
  creativeId?: string;
  partnerId?: string;
  contractSlotId?: string;
}

// Партнёр/рекламодатель (spec_5).
export interface Partner {
  id: string;
  name: string;
}

// Аналитика / proof-of-play (spec_5).
export interface PlayShot {
  id: string;
  eventId: string;
  phase: "start" | "middle" | "end";
  capturedAt: string;
  path: string;
  width: number;
  height: number;
}
export interface PlayEvent {
  id: string;
  sequence: number;
  playerId: string;
  playerName: string;
  zoneId: string;
  playlistId: string;
  slotIndex: number;
  assetId: string;
  assetName: string;
  overlayAssetId: string;
  overlayName: string;
  creativeId: string;
  partnerId: string;
  partnerName: string;
  contractSlotId: string;
  startedAt: string;
  endedAt: string | null;
  durationS: number;
  ok: boolean;
  shots: PlayShot[];
}
export interface CountRow {
  playlistId: string;
  slotIndex: number;
  assetId: string;
  assetName: string;
  count: number;
}
export interface ScreenTimeRow {
  partnerId: string;
  partnerName: string;
  plays: number;
  screenTimeS: number;
  sharePct: number;
}
export interface Playlist {
  id: string;
  items: PlaylistItem[];
  loop: boolean;
  // Вычисляемые сервером (spec_2 §3): готовность к показу и список недостающих медиа.
  ready?: boolean;
  missingAssets?: string[];
}
export interface Asset {
  id: string;
  kind: AssetKind;
  name?: string; // оригинальное имя файла (spec_5)
  path: string;
  thumb: string;
  width: number;
  height: number;
  durationS: number;
  widgetUrl: string;
  createdAt: string;
}
export interface Window {
  days: number[];
  start: string;
  end: string;
}
export interface Schedule {
  id: string;
  compositionId: string;
  window: Window;
  priority: number;
}

export interface ZoneStat {
  playingAssetId: string;
  ok: boolean;
}
export interface RendererStatus {
  clients: number;
  lastHeartbeat: number;
  zones: Record<string, ZoneStat>;
  errors: string[];
}
export interface Status {
  renderer: RendererStatus;
  compositionId: string;
}

// Недельный календарь плана + прогресс загрузки медиа (spec_10).
export type SlotState = "free" | "ready" | "downloading" | "verifying" | "pending" | "failed";
export interface PlanWeekOverlay {
  assetSha: string;
  name: string;
  state: SlotState;
  percent?: number;
}
export interface PlanWeekContent {
  assetSha: string;
  name: string;
  kind: string;
  sizeBytes: number;
  durSec: number;
  width: number;
  height: number;
  creativeId?: string;
  partnerId?: string;
  contractSlotId?: string;
  overlay?: PlanWeekOverlay | null;
}
export interface PlanWeekSlot {
  pos: number;
  state: SlotState;
  percent?: number;
  content?: PlanWeekContent | null;
}
export interface PlanWeekDay {
  date: string;
  isToday: boolean;
  onAir: boolean;
  dayReady: boolean;
  capacity: number;
  filled: number;
  slots: PlanWeekSlot[];
}
export interface PlanWeekMedia {
  ready: number;
  total: number;
  bytesReady: number;
  bytesTotal: number;
  percent: number;
}
export interface PlanWeek {
  available: boolean;
  timezone?: string;
  today?: string;
  revision?: string;
  generatedAt?: string;
  media: PlanWeekMedia;
  diskFreeBytes?: number;
  days: PlanWeekDay[];
}

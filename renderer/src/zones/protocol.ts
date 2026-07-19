// Протокол parent (compositor) ↔ zone (iframe) поверх postMessage.
// Backend шлёт зоне плейлист по WS; compositor резолвит ассеты и форвардит сюда (§5.2).

export type ResolvedFit = "cover" | "contain";

export type OverlayTarget = "ad_overlay" | "fullscreen";

export type MediaKind = "video" | "image" | "alpha_video" | "widget";

// Расположение альфа-слоя (spec_13 §6): на весь экран / поверх рекламной зоны /
// на заданные области-четырёхугольники (px панели).
export type AlphaPlacement = "fullscreen" | "adzone" | "regions";

export interface PointPx {
  x: number;
  y: number;
}
export interface QuadPx {
  tl: PointPx;
  tr: PointPx;
  br: PointPx;
  bl: PointPx;
}

// Одна резолвнутая версия элемента (spec_13 §5): ассет → URL + kind.
export interface ResolvedVersion {
  assetId: string;
  url: string;
  kind: MediaKind;
}

// Резолвнутое окно time_of_day-виджета (spec_15 §5): ролик окна → URL + kind +
// asset_id/ярлык (для атрибуции сыгравшего ролика, §10).
export interface ResolvedTimeSlot {
  fromMin: number;
  toMin: number;
  url: string;
  kind: MediaKind;
  assetId: string;
  label?: string;
}

// Резолвнутый порог температурного виджета (spec_14 §5): ролик порога → URL + kind.
export interface ResolvedTempThreshold {
  atOrAboveC: number;
  url: string;
  kind: MediaKind;
  assetId: string;
  label?: string;
}

// Резолвнутый виджет версии (spec_14/15 §5): селектор ролика по сигналу; слоты уже с URL.
export interface ResolvedWidget {
  type: "time_of_day" | "temperature";
  timeOfDay?: { tz?: string; slots: ResolvedTimeSlot[] };
  temperature?: {
    citySource: "screen" | "fixed";
    fixedCity?: string;
    thresholds: ResolvedTempThreshold[];
    staleAfterMin: number;
    hysteresisC?: number;
  };
}

// Показание погоды для рендерера (spec_14 §7/§8): t° города. screen=true — город экрана.
export interface WeatherReading {
  city: string;
  tempC: number;
  observedAt: string; // RFC3339
  stale: boolean;
  screen: boolean;
}

// Резолвнутая версия базы (spec_13 §5, spec_15 §5): базовый ролик версии + опц. виджет.
export interface ResolvedBaseVersion {
  assetId: string;
  url: string;
  kind: MediaKind;
  widget?: ResolvedWidget;
}

// Резолвнутый альфа-слой креатива (spec_13 §6): расположение, геометрия и версии
// (порядок = ротация по циклам §5).
export interface ResolvedAlpha {
  placement: AlphaPlacement;
  regions?: QuadPx[];
  versions: ResolvedVersion[];
}

// Резолвнутый элемент плейлиста: ассет уже превращён в URL + kind.
export interface ResolvedItem {
  assetId: string;
  url: string;
  kind: MediaKind;
  fit: ResolvedFit;
  durSec: number; // 0 для видео → играем по своей длине
  widgetUrl?: string;
  // Альфа-оверлей legacy-зеркала (для атрибуции аналитики §5); ""=нет.
  overlayAssetId?: string;
  overlayTarget?: OverlayTarget;
  // Креатив v2 (spec_13): версии базового ролика (ротация по циклам) и альфа-слои.
  // Пусто → играем legacy-поля url/kind + overlay (фолбэк §8.3). spec_15 §5: версия
  // может нести виджет — селектор ролика по сигналу внутри версии.
  baseVersions?: ResolvedBaseVersion[];
  alpha?: ResolvedAlpha[];
}

// Конкретный альфа-слой на текущий цикл (версия уже выбрана §5) — parent рисует его
// поверх зон (fullscreen/adzone/regions с гомографией, §9.3).
export interface ResolvedAlphaInstance {
  placement: AlphaPlacement;
  regions?: QuadPx[];
  url: string;
  kind: MediaKind;
}

export interface ResolvedPlaylist {
  id: string;
  loop: boolean;
  items: ResolvedItem[];
}

// Parent → zone.
export type ParentMessage =
  | { source: "ledcast-parent"; type: "setPlaylist"; zoneId: string; playlist: ResolvedPlaylist }
  | { source: "ledcast-parent"; type: "swap"; zoneId: string; assetId: string }
  // Показания t° для температурного виджета (spec_14 §7/§8): зоны — изолированные
  // iframe со своим JS-контекстом, поэтому погоду надо доставлять в них явно, как
  // плейлист (иначе выбор ролика в зоне видит пустой кэш и играет базу).
  | { source: "ledcast-parent"; type: "setWeather"; readings: WeatherReading[] };

// Zone → parent.
export type ZoneMessage =
  | { source: "ledcast-zone"; type: "ready" } // зона смонтирована; parent (пере)шлёт плейлист
  // status несёт всё для аналитики (spec_5): слот, длительность, оверлей текущего элемента.
  | {
      source: "ledcast-zone";
      type: "status";
      zoneId: string;
      playingAssetId: string;
      ok: boolean;
      slotIndex: number;
      durSec: number;
      overlayAssetId: string;
      playedLabel: string; // ярлык окна/порога виджета (spec_14/15 §10), "" если нет
      playedTempC: number | null; // t° на момент показа (spec_14 §8), null если не темп-виджет
    }
  | { source: "ledcast-zone"; type: "error"; zoneId: string; message: string }
  // На каждой смене элемента/цикла зона сообщает альфа-слои текущего креатива с уже
  // выбранными по циклу версиями (spec_13 §5/§9); parent их рисует. []=снять альфу.
  | { source: "ledcast-zone"; type: "alpha"; zoneId: string; instances: ResolvedAlphaInstance[] };

export function isParentMessage(d: unknown): d is ParentMessage {
  return !!d && typeof d === "object" && (d as any).source === "ledcast-parent";
}

export function isZoneMessage(d: unknown): d is ZoneMessage {
  return !!d && typeof d === "object" && (d as any).source === "ledcast-zone";
}

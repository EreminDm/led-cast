// Протокол parent (compositor) ↔ zone (iframe) поверх postMessage.
// Backend шлёт зоне плейлист по WS; compositor резолвит ассеты и форвардит сюда (§5.2).

export type ResolvedFit = "cover" | "contain";

export type OverlayTarget = "ad_overlay" | "fullscreen";

// Резолвнутый элемент плейлиста: ассет уже превращён в URL + kind.
export interface ResolvedItem {
  assetId: string;
  url: string;
  kind: "video" | "image" | "alpha_video" | "widget";
  fit: ResolvedFit;
  durSec: number; // 0 для видео → играем по своей длине
  widgetUrl?: string;
  // Альфа-оверлей, играющий одновременно (опционально). assetId резолвится parent'ом.
  overlayAssetId?: string;
  overlayTarget?: OverlayTarget;
}

export interface ResolvedPlaylist {
  id: string;
  loop: boolean;
  items: ResolvedItem[];
}

// Parent → zone.
export type ParentMessage =
  | { source: "ledcast-parent"; type: "setPlaylist"; zoneId: string; playlist: ResolvedPlaylist }
  | { source: "ledcast-parent"; type: "swap"; zoneId: string; assetId: string };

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
    }
  | { source: "ledcast-zone"; type: "error"; zoneId: string; message: string }
  // На каждой смене элемента зона сообщает оверлей текущего элемента (parent управляет слоем).
  | { source: "ledcast-zone"; type: "overlay"; zoneId: string; overlayAssetId: string; target: OverlayTarget };

export function isParentMessage(d: unknown): d is ParentMessage {
  return !!d && typeof d === "object" && (d as any).source === "ledcast-parent";
}

export function isZoneMessage(d: unknown): d is ZoneMessage {
  return !!d && typeof d === "object" && (d as any).source === "ledcast-zone";
}

import { ZonePlayer } from "./player";
import { isParentMessage, type ZoneMessage } from "./protocol";
import { setWeather } from "./widget";

// mountPlaylistZone — рантайм зоны-плейлиста (ad). Слушает команды parent'а
// (setPlaylist/swap), играет с кроссфейдом, репортит статус наверх (§5.2).
export function mountPlaylistZone(root: HTMLElement): void {
  const player = new ZonePlayer(root);
  let zoneId = "";

  const post = (m: ZoneMessage) => window.parent.postMessage(m, "*");

  player.onStatus = (assetId, ok, slotIndex, durSec, overlayAssetId, playedLabel, playedTempC) =>
    post({ source: "ledcast-zone", type: "status", zoneId, playingAssetId: assetId, ok, slotIndex, durSec, overlayAssetId, playedLabel, playedTempC });
  player.onError = (message) => post({ source: "ledcast-zone", type: "error", zoneId, message });
  player.onAlpha = (instances) => post({ source: "ledcast-zone", type: "alpha", zoneId, instances });

  window.addEventListener("message", (ev) => {
    const d = ev.data;
    if (!isParentMessage(d)) return;
    if (d.type === "setPlaylist") {
      zoneId = d.zoneId;
      player.setPlaylist(d.playlist);
    } else if (d.type === "swap") {
      player.swapTo(d.assetId);
    } else if (d.type === "setWeather") {
      setWeather(d.readings); // t° для температурного виджета (spec_14) — в кэш этого iframe
    }
  });

  // Анонсируем готовность — parent (пере)шлёт актуальный плейлист.
  post({ source: "ledcast-zone", type: "ready" });
}

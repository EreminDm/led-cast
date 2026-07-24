import "./styles.css";
import { applyLicenseState, type LicenseState } from "./license";
import { Compositor } from "./compositor";
import { AssetCatalog } from "./assets";
import { Analytics } from "./analytics";
import { DEFAULT_COMPOSITION, RENDERER_VERSION } from "./config";
import { WsClient } from "./ws";
import type { Composition, Playlist } from "./types";
import type { WeatherReading } from "./zones/protocol";

// Renderer bootstrap (M2): каталог ассетов → дефолт-сцена → WS как источник истины.
const root = document.getElementById("root");
if (!root) throw new Error("#root not found");

const catalog = new AssetCatalog();

let ws: WsClient;

// Аналитика (proof-of-play, spec_5): скриншоты снимает compositor.
const analytics = new Analytics((shotWidth) => compositor.captureScreen(shotWidth));

const compositor = new Compositor(root, catalog, {
  // Статусы зон уходят на backend по WS (§6.2).
  onZoneStatus: (zoneId, playingAssetId, ok) =>
    ws?.send({ type: "zoneStatus", target: null, payload: { zoneId, playingAssetId, ok } }),
  onZoneError: (zoneId, message) =>
    ws?.send({ type: "error", target: null, payload: { zoneId, message } }),
  // Показ элемента → событие аналитики (spec_5).
  onZonePlay: (info) => void analytics.onPlay(info),
});

// setZonePlaylist приходит с assetId-элементами; резолвим через каталог.
// Если в плейлисте есть незнакомый (свежезагруженный) ассет — обновляем каталог.
//
// Смотрим ВСЕ ссылки, а не только число элементов: раньше каталог перечитывался,
// лишь когда не резолвился целый элемент. Но вторая версия ролика (spec_13 §5),
// альфа-слой или окно виджета — это ассет ВНУТРИ элемента; при его пропаже
// элемент всё равно резолвился по первой версии, счётчик сходился, и каталог не
// обновлялся. Из-за этого версия, докачанная после последней загрузки страницы,
// молча выпадала навсегда — экран крутил только первую.
async function applyZonePlaylist(zoneId: string, playlist: Playlist) {
  if (catalog.missingAssetIds(playlist).length) {
    try {
      await catalog.refresh();
    } catch (e) {
      console.warn("[ledcast] catalog refresh failed", e);
    }
  }
  compositor.applyZonePlaylist(zoneId, catalog.resolvePlaylist(playlist));
}

// Гарантируем наличие ассета в каталоге (для source слоя после ingest).
async function ensureAsset(id: string) {
  if (id && !catalog.get(id)) {
    try {
      await catalog.refresh();
    } catch (e) {
      console.warn("[ledcast] catalog refresh failed", e);
    }
  }
}

ws = new WsClient({
  rendererVersion: RENDERER_VERSION,
  canvas: { w: window.innerWidth, h: window.innerHeight },
  handlers: {
    setComposition(comp: Composition) {
      console.info("[ledcast] setComposition", { name: comp.name, canvas: comp.canvas });
      compositor.setComposition(comp);
    },
    setZonePlaylist(payload: any) {
      if (payload?.zoneId && payload?.playlist) void applyZonePlaylist(payload.zoneId, payload.playlist);
    },
    swapZone(payload: any) {
      if (payload?.zoneId && payload?.assetId) compositor.swapZone(payload.zoneId, payload.assetId);
    },
    reloadZone(zoneId: string) {
      compositor.reloadZone(zoneId);
    },
    showLayer(payload: any) {
      if (payload?.layerId) compositor.showLayer(payload.layerId, payload.transition);
    },
    hideLayer(payload: any) {
      if (payload?.layerId) compositor.hideLayer(payload.layerId, payload.transition);
    },
    license(payload: any) {
      applyLicenseState((payload ?? {}) as LicenseState);
    },
    patchLayer(payload: any) {
      if (!payload?.layerId) return;
      void ensureAsset(payload.source).then(() =>
        compositor.patchLayer(payload.layerId, payload.opacity, payload.source),
      );
    },
    // preload (M4) — позже.
  },
});

// Поллинг t° для температурного виджета (spec_14 §7/§8): backend отдаёт последние
// известные t° (город экрана + фиксированные), рендерер кэширует и выбирает базу по
// ним. Раз в 5 мин — t° меняется медленно; ошибка → сохраняем прежнее (офлайн).
async function pollWeather() {
  try {
    const r = await fetch("/api/weather", { cache: "no-store" });
    if (r.ok) compositor.setWeather((await r.json()) as WeatherReading[]);
  } catch {
    /* сохраняем прежние показания */
  }
}

async function boot() {
  compositor.setComposition(DEFAULT_COMPOSITION); // мгновенная картинка (offline-first, §11)
  void analytics.init(); // подтянуть shotWidth/sampleEveryN (spec_5)
  try {
    await catalog.refresh(); // каталог нужен до резолва плейлистов
  } catch (e) {
    console.warn("[ledcast] asset catalog refresh failed", e);
  }
  void pollWeather();
  window.setInterval(() => void pollWeather(), 30 * 1000); // t° меняется медленно, но опрос локальный и дешёвый — держим кэш свежим, чтобы не залипать между сменами конфига/показаний
  ws.connect();
}

void boot();
console.info("[ledcast] renderer booted (M2)", { version: RENDERER_VERSION });

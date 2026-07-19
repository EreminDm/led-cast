import type { Composition, Size, Transition, Zone } from "./types";
import { zoneStubURL } from "./config";
import { LayerManager } from "./layers";
import { AlphaRenderer } from "./alpha";
import { captureScreen } from "./capture";
import type { AssetCatalog } from "./assets";
import type { PlayInfo } from "./analytics";
import type { ResolvedPlaylist, WeatherReading } from "./zones/protocol";
import { isZoneMessage } from "./zones/protocol";

export interface CompositorCallbacks {
  onZoneStatus?: (zoneId: string, playingAssetId: string, ok: boolean) => void;
  onZoneError?: (zoneId: string, message: string) => void;
  // Показ элемента в зоне-плейлисте → аналитика (spec_5).
  onZonePlay?: (info: PlayInfo) => void;
}

// Compositor строит и пересобирает поверхность экрана из Composition.
// Зоны — изолированные iframe (§5.2); плейлисты форвардятся в них по postMessage.
// Инвариант: рендер 1:1, .screen = размер canvas, пиннится в (0,0) (§5.5).
export class Compositor {
  private root: HTMLElement;
  private cb: CompositorCallbacks;
  private layers: LayerManager;
  private alpha: AlphaRenderer | null = null; // динамические альфа-слои креатива (spec_13 §9)
  private screen: HTMLDivElement | null = null;

  private zoneEls = new Map<string, HTMLIFrameElement>();
  private readyZones = new Set<string>();
  private pendingPlaylists = new Map<string, ResolvedPlaylist>();
  private lastWeather: WeatherReading[] = []; // последние t° — форвардим в зоны и дошлём новым по ready (spec_14)

  // Геометрия текущей композиции — для full-screen скриншотов аналитики (spec_5).
  private zones: Zone[] = [];
  private canvas: Size = { w: 0, h: 0 };

  constructor(root: HTMLElement, catalog: AssetCatalog, cb: CompositorCallbacks = {}) {
    this.root = root;
    this.cb = cb;
    this.layers = new LayerManager(catalog);
    window.addEventListener("message", (ev) => this.onZoneMessage(ev));
  }

  // Полная пересборка под композицию (команда setComposition).
  setComposition(comp: Composition): void {
    this.root.replaceChildren();
    this.zoneEls.clear();
    this.readyZones.clear();
    this.pendingPlaylists.clear();
    this.zones = comp.zones;
    this.canvas = comp.canvas;

    const screen = document.createElement("div");
    screen.className = "screen";
    screen.style.width = `${comp.canvas.w}px`;
    screen.style.height = `${comp.canvas.h}px`;

    for (const zone of comp.zones) {
      screen.appendChild(this.buildZone(zone));
    }

    // Предзаданные слои композиции (§5.4) — управляются WS-командами showLayer/…
    this.layers.mount(screen, comp.layers, comp.zones);
    // Динамические альфа-слои креатива из плейлиста (spec_13 §9): поверх зон.
    const adRect = comp.zones.find((z) => z.kind === "ad")?.rect ?? null;
    this.alpha = new AlphaRenderer(screen, adRect);

    this.root.appendChild(screen);
    this.screen = screen;
  }

  // Команды слоёв (§6.2).
  showLayer(layerId: string, transition?: Transition): void {
    this.layers.showLayer(layerId, transition);
  }
  hideLayer(layerId: string, transition?: Transition): void {
    this.layers.hideLayer(layerId, transition);
  }
  patchLayer(layerId: string, opacity?: number, source?: string): void {
    this.layers.patchLayer(layerId, opacity, source);
  }

  private buildZone(zone: Zone): HTMLDivElement {
    const wrap = document.createElement("div");
    wrap.className = "zone";
    wrap.dataset.zone = zone.kind;
    wrap.dataset.zoneId = zone.id;
    wrap.style.left = `${zone.rect.x}px`;
    wrap.style.top = `${zone.rect.y}px`;
    wrap.style.width = `${zone.rect.w}px`;
    wrap.style.height = `${zone.rect.h}px`;

    const iframe = document.createElement("iframe");
    iframe.src = zoneStubURL(zone.kind);
    iframe.dataset.zone = zone.kind;
    wrap.appendChild(iframe);

    this.zoneEls.set(zone.id, iframe);
    return wrap;
  }

  // Применить плейлист к зоне (команда setZonePlaylist, уже резолвнутый в URL/kind).
  applyZonePlaylist(zoneId: string, playlist: ResolvedPlaylist): void {
    this.pendingPlaylists.set(zoneId, playlist);
    if (this.readyZones.has(zoneId)) {
      this.postToZone(zoneId, { source: "ledcast-parent", type: "setPlaylist", zoneId, playlist });
    }
  }

  // Принудительный свап элемента зоны (команда swapZone).
  swapZone(zoneId: string, assetId: string): void {
    this.postToZone(zoneId, { source: "ledcast-parent", type: "swap", zoneId, assetId });
  }

  // Разослать показания t° во все зоны (spec_14 §7/§8): зоны — изолированные iframe,
  // выбор ролика температурным виджетом идёт внутри них, поэтому кэш надо доставить
  // явно. Кэшируем — новую/перезагруженную зону догоним по её ready.
  setWeather(readings: WeatherReading[]): void {
    this.lastWeather = readings ?? [];
    for (const zoneId of this.readyZones) {
      this.postToZone(zoneId, { source: "ledcast-parent", type: "setWeather", readings: this.lastWeather });
    }
  }

  // Хард-перезагрузка iframe зоны (команда reloadZone). После reload зона
  // снова пришлёт ready → перешлём pending-плейлист.
  reloadZone(zoneId: string): void {
    const iframe = this.zoneEls.get(zoneId);
    if (!iframe) return;
    this.readyZones.delete(zoneId);
    iframe.src = iframe.src;
  }

  private postToZone(zoneId: string, msg: unknown): void {
    const iframe = this.zoneEls.get(zoneId);
    iframe?.contentWindow?.postMessage(msg, "*");
  }

  private zoneIdForWindow(src: unknown): string | null {
    for (const [zoneId, iframe] of this.zoneEls) {
      if (iframe.contentWindow === src) return zoneId;
    }
    return null;
  }

  private onZoneMessage(ev: MessageEvent): void {
    const d = ev.data;
    if (!isZoneMessage(d)) return;
    const zoneId = this.zoneIdForWindow(ev.source);
    if (!zoneId) return;

    switch (d.type) {
      case "ready": {
        this.readyZones.add(zoneId);
        const pending = this.pendingPlaylists.get(zoneId);
        if (pending) {
          this.postToZone(zoneId, { source: "ledcast-parent", type: "setPlaylist", zoneId, playlist: pending });
        }
        // Догоняем зону текущими t° (spec_14): она могла смонтироваться после опроса погоды.
        if (this.lastWeather.length) {
          this.postToZone(zoneId, { source: "ledcast-parent", type: "setWeather", readings: this.lastWeather });
        }
        break;
      }
      case "status":
        this.cb.onZoneStatus?.(zoneId, d.playingAssetId, d.ok);
        // Аналитика показа (spec_5): playlistId берём из присланного зоне плейлиста.
        this.cb.onZonePlay?.({
          zoneId,
          playlistId: this.pendingPlaylists.get(zoneId)?.id ?? "",
          slotIndex: d.slotIndex,
          assetId: d.playingAssetId,
          overlayAssetId: d.overlayAssetId,
          durSec: d.durSec,
          playedLabel: d.playedLabel,
          playedTempC: d.playedTempC,
        });
        break;
      case "error":
        this.cb.onZoneError?.(zoneId, d.message);
        break;
      case "alpha":
        // Альфа-слои текущего креатива (версии выбраны по циклу §5): рисуем поверх
        // зон (fullscreen/adzone/regions с гомографией §9.3). [] — снять альфу.
        this.alpha?.apply(d.instances);
        break;
    }
  }

  // captureScreen снимает кадр всего экрана для аналитики (spec_5 §6).
  async captureScreen(shotWidth: number): Promise<Blob | null> {
    if (!this.screen) return null;
    return captureScreen(this.screen, this.zoneEls, this.zones, this.canvas, shotWidth);
  }

  get canvasMounted(): boolean {
    return this.screen !== null;
  }
}

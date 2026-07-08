import type { Composition, Size, Transition, Zone } from "./types";
import { zoneStubURL } from "./config";
import { LayerManager } from "./layers";
import { captureScreen } from "./capture";
import type { AssetCatalog } from "./assets";
import type { PlayInfo } from "./analytics";
import type { ResolvedPlaylist } from "./zones/protocol";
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
  private screen: HTMLDivElement | null = null;

  private zoneEls = new Map<string, HTMLIFrameElement>();
  private readyZones = new Set<string>();
  private pendingPlaylists = new Map<string, ResolvedPlaylist>();

  // Слои текущей композиции по типу (для оверлеев из плейлиста) + активный playlist-оверлей.
  private layersByKind = new Map<string, string>();
  private playlistOverlayLayerId: string | null = null;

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
    this.layersByKind.clear();
    this.playlistOverlayLayerId = null;
    this.zones = comp.zones;
    this.canvas = comp.canvas;
    for (const l of comp.layers) this.layersByKind.set(l.kind, l.id);

    const screen = document.createElement("div");
    screen.className = "screen";
    screen.style.width = `${comp.canvas.w}px`;
    screen.style.height = `${comp.canvas.h}px`;

    for (const zone of comp.zones) {
      screen.appendChild(this.buildZone(zone));
    }

    // Альфа-слои (§5.4) — поверх зон, держим смонтированными.
    this.layers.mount(screen, comp.layers, comp.zones);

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
        });
        break;
      case "error":
        this.cb.onZoneError?.(zoneId, d.message);
        break;
      case "overlay":
        this.applyPlaylistOverlay(d.overlayAssetId, d.target);
        break;
    }
  }

  // Оверлей из плейлиста: показывает альфа-слой (ad_overlay/fullscreen) с источником
  // overlayAssetId, пока играет элемент; "" — снимает текущий playlist-оверлей.
  private applyPlaylistOverlay(overlayAssetId: string, target: string): void {
    const fade = { kind: "fade" as const, durMs: 300 };
    if (!overlayAssetId) {
      if (this.playlistOverlayLayerId) {
        this.layers.hideLayer(this.playlistOverlayLayerId, fade);
        this.playlistOverlayLayerId = null;
      }
      return;
    }
    const layerId = this.layersByKind.get(target);
    if (!layerId) return;
    // сменили целевой слой — спрятать предыдущий
    if (this.playlistOverlayLayerId && this.playlistOverlayLayerId !== layerId) {
      this.layers.hideLayer(this.playlistOverlayLayerId, fade);
    }
    this.layers.patchLayer(layerId, undefined, overlayAssetId);
    this.layers.showLayer(layerId, fade);
    this.playlistOverlayLayerId = layerId;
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

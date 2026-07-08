import type { Layer, Transition, Zone } from "./types";
import type { AssetCatalog } from "./assets";

interface LayerEntry {
  el: HTMLDivElement;
  source: string;
  targetOpacity: number; // прозрачность в показанном состоянии (0..1)
  visible: boolean;
}

// LayerManager — альфа-слои поверх зон (§5.4). Источник слоя:
//   пусто        → полупрозрачная чёрная плашка (затемнение/тейковер-фон);
//   image (PNG-α) → <img>, композитится по альфе;
//   alpha_video  → <video> VP9-alpha WebM, нативная прозрачность Chromium.
// Включение/затухание — opacity-transition с длительностью из Transition (§5.1).
export class LayerManager {
  private catalog: AssetCatalog;
  private entries = new Map<string, LayerEntry>();

  constructor(catalog: AssetCatalog) {
    this.catalog = catalog;
  }

  // Построить слои внутри .screen по композиции. Держим смонтированными сверху (§5.4).
  mount(screen: HTMLElement, layers: Layer[], zones: Zone[]): void {
    this.entries.clear();
    for (const layer of layers) {
      const el = document.createElement("div");
      el.className = `layer ${layer.kind === "fullscreen" ? "fullscreen" : "ad-overlay"}`;
      el.dataset.layer = layer.id;
      el.style.zIndex = String(layer.z);

      if (layer.kind === "ad_overlay") {
        const target = zones.find((z) => z.id === layer.target);
        if (target) {
          el.style.left = `${target.rect.x}px`;
          el.style.top = `${target.rect.y}px`;
          el.style.width = `${target.rect.w}px`;
          el.style.height = `${target.rect.h}px`;
        }
      }

      this.applySource(el, layer.source);

      // Начальное состояние без анимации.
      el.style.setProperty("--fade", "0ms");
      el.style.opacity = String(layer.visible ? layer.opacity : 0);
      requestAnimationFrame(() => el.style.removeProperty("--fade"));

      screen.appendChild(el);
      this.entries.set(layer.id, {
        el,
        source: layer.source,
        targetOpacity: layer.opacity,
        visible: layer.visible,
      });
    }
  }

  showLayer(id: string, t?: Transition): void {
    const e = this.entries.get(id);
    if (!e) return;
    e.el.style.setProperty("--fade", `${t?.durMs ?? 400}ms`);
    // двойной rAF — гарантируем применение текущего состояния перед transition
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        e.el.style.opacity = String(e.targetOpacity);
      }),
    );
    e.visible = true;
    e.el.querySelector("video")?.play().catch(() => {});
  }

  hideLayer(id: string, t?: Transition): void {
    const e = this.entries.get(id);
    if (!e) return;
    e.el.style.setProperty("--fade", `${t?.durMs ?? 400}ms`);
    e.el.style.opacity = "0";
    e.visible = false;
  }

  patchLayer(id: string, opacity?: number, source?: string): void {
    const e = this.entries.get(id);
    if (!e) return;
    if (source !== undefined && source !== e.source) {
      this.applySource(e.el, source);
      e.source = source;
    }
    if (opacity !== undefined) {
      e.targetOpacity = opacity;
      if (e.visible) e.el.style.opacity = String(opacity);
    }
  }

  private applySource(el: HTMLDivElement, source: string): void {
    el.replaceChildren();
    if (!source) {
      // translucent: чёрная плашка, итоговая прозрачность задаётся opacity слоя.
      el.style.background = "#000";
      return;
    }
    el.style.background = "transparent";
    const asset = this.catalog.get(source);
    if (!asset) {
      console.warn("[ledcast] layer source asset not found:", source);
      return;
    }
    const url = this.catalog.url(asset);
    if (asset.kind === "alpha_video" || asset.kind === "video") {
      const v = document.createElement("video");
      v.src = url;
      v.muted = true;
      v.loop = true;
      v.autoplay = true;
      v.playsInline = true;
      v.style.cssText = "width:100%;height:100%;object-fit:contain;display:block;";
      el.appendChild(v);
      v.play().catch(() => {});
    } else {
      const img = new Image();
      img.src = url;
      img.style.cssText = "width:100%;height:100%;object-fit:contain;display:block;";
      el.appendChild(img);
    }
  }
}

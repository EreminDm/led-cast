import type { Rect } from "./types";
import type { QuadPx, ResolvedAlphaInstance } from "./zones/protocol";

// AlphaRenderer — динамические альфа-слои креатива поверх зон (spec_13 §9). В отличие
// от предзаданных слоёв композиции (LayerManager), строит слои НА ЛЕТУ из присланных
// зоной инстансов (версия уже выбрана по циклу §5): на весь экран / поверх рекламной
// зоны / на области-четырёхугольники с проективной гомографией (§9.3). Двойная
// буферизация с кроссфейдом на смене креатива/цикла.
export class AlphaRenderer {
  private container: HTMLDivElement;
  private current: HTMLDivElement | null = null;
  private adRect: Rect | null;
  private readonly fadeMs: number;

  constructor(screen: HTMLElement, adRect: Rect | null, fadeMs = 400) {
    this.adRect = adRect;
    this.fadeMs = fadeMs;
    this.container = document.createElement("div");
    this.container.className = "alpha-root";
    // Поверх зон, но клики не перехватываем; координаты 1:1 с .screen (px панели).
    this.container.style.cssText = "position:absolute;inset:0;pointer-events:none;z-index:40;overflow:hidden;";
    screen.appendChild(this.container);
  }

  // apply рисует набор альфа-слоёв текущего креатива; [] снимает альфу (кроссфейд).
  apply(instances: ResolvedAlphaInstance[]): void {
    const buf = document.createElement("div");
    buf.style.cssText = `position:absolute;inset:0;opacity:0;transition:opacity ${this.fadeMs}ms ease;will-change:opacity;`;
    for (const inst of instances) this.buildInstance(buf, inst);
    this.container.appendChild(buf);

    const prev = this.current;
    this.current = buf;
    // двойной rAF — гарантируем стартовое состояние перед transition
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        buf.style.opacity = "1";
        if (prev) prev.style.opacity = "0";
      }),
    );
    if (prev) window.setTimeout(() => prev.remove(), this.fadeMs + 60);
  }

  private buildInstance(buf: HTMLDivElement, inst: ResolvedAlphaInstance): void {
    if (inst.placement === "regions" && inst.regions && inst.regions.length) {
      for (const q of inst.regions) buf.appendChild(this.regionEl(inst, q));
      return;
    }
    if (inst.placement === "adzone" && this.adRect) {
      const el = document.createElement("div");
      const r = this.adRect;
      el.style.cssText = `position:absolute;left:${r.x}px;top:${r.y}px;width:${r.w}px;height:${r.h}px;`;
      el.appendChild(this.mediaEl(inst, "contain"));
      buf.appendChild(el);
      return;
    }
    // fullscreen (и фолбэк adzone без rect) — на весь экран.
    const el = document.createElement("div");
    el.style.cssText = "position:absolute;inset:0;";
    el.appendChild(this.mediaEl(inst, "contain"));
    buf.appendChild(el);
  }

  // regionEl — прямоугольник BASE×BASE в (0,0), проективно натянутый на 4 угла quad
  // через matrix3d (§9.3); содержимое заполняет бокс (object-fit:fill) → маппится
  // от угла к углу области.
  private regionEl(inst: ResolvedAlphaInstance, q: QuadPx): HTMLDivElement {
    const BASE = 1000;
    const el = document.createElement("div");
    el.style.cssText =
      `position:absolute;left:0;top:0;width:${BASE}px;height:${BASE}px;` +
      `transform-origin:0 0;overflow:hidden;`;
    el.style.transform = quadToMatrix3d(BASE, BASE, q);
    el.appendChild(this.mediaEl(inst, "fill"));
    return el;
  }

  private mediaEl(inst: ResolvedAlphaInstance, fit: "contain" | "fill"): HTMLElement {
    if (inst.kind === "video" || inst.kind === "alpha_video") {
      const v = document.createElement("video");
      v.src = inst.url;
      v.muted = true;
      // Альфа привязана к слоту (spec_13 §6.5): проигрывается ОДИН раз, без зацикливания;
      // по концу ПЛАВНО ИСЧЕЗАЕТ (opacity→0), а не замирает на кадре — дальше слот
      // играет только базой. Перезапуск с нуля происходит сам при повторе слота по
      // плейлисту (на каждую активацию строится свежий элемент).
      v.loop = false;
      v.autoplay = true;
      v.playsInline = true;
      v.style.cssText = `width:100%;height:100%;object-fit:${fit};display:block;transition:opacity 400ms ease;`;
      v.addEventListener("ended", () => { v.style.opacity = "0"; });
      v.play().catch(() => {});
      return v;
    }
    const img = new Image();
    img.src = inst.url;
    img.style.cssText = `width:100%;height:100%;object-fit:${fit};display:block;`;
    return img;
  }
}

// --- Гомография прямоугольник → четырёхугольник (проективное преобразование) ---
// Классический вывод CSS matrix3d из 4 пар углов (franklinta.com/2014/09/08).

function adj(m: number[]): number[] {
  return [
    m[4] * m[8] - m[5] * m[7], m[2] * m[7] - m[1] * m[8], m[1] * m[5] - m[2] * m[4],
    m[5] * m[6] - m[3] * m[8], m[0] * m[8] - m[2] * m[6], m[2] * m[3] - m[0] * m[5],
    m[3] * m[7] - m[4] * m[6], m[1] * m[6] - m[0] * m[7], m[0] * m[4] - m[1] * m[3],
  ];
}

function multmm(a: number[], b: number[]): number[] {
  const c = new Array<number>(9);
  for (let i = 0; i < 3; i++) {
    for (let j = 0; j < 3; j++) {
      let cij = 0;
      for (let k = 0; k < 3; k++) cij += a[3 * i + k] * b[3 * k + j];
      c[3 * i + j] = cij;
    }
  }
  return c;
}

function multmv(m: number[], v: number[]): number[] {
  return [
    m[0] * v[0] + m[1] * v[1] + m[2] * v[2],
    m[3] * v[0] + m[4] * v[1] + m[5] * v[2],
    m[6] * v[0] + m[7] * v[1] + m[8] * v[2],
  ];
}

function basisToPoints(x1: number, y1: number, x2: number, y2: number, x3: number, y3: number, x4: number, y4: number): number[] {
  const m = [x1, x2, x3, y1, y2, y3, 1, 1, 1];
  const v = multmv(adj(m), [x4, y4, 1]);
  return multmm(m, [v[0], 0, 0, 0, v[1], 0, 0, 0, v[2]]);
}

function general2DProjection(
  x1s: number, y1s: number, x1d: number, y1d: number,
  x2s: number, y2s: number, x2d: number, y2d: number,
  x3s: number, y3s: number, x3d: number, y3d: number,
  x4s: number, y4s: number, x4d: number, y4d: number,
): number[] {
  const s = basisToPoints(x1s, y1s, x2s, y2s, x3s, y3s, x4s, y4s);
  const d = basisToPoints(x1d, y1d, x2d, y2d, x3d, y3d, x4d, y4d);
  return multmm(d, adj(s));
}

// quadToMatrix3d — CSS matrix3d, отображающий прямоугольник [0..w]×[0..h] на углы
// quad (tl,tr,br,bl) в px .screen (spec_13 §9.3). Работает и для скошенных областей.
export function quadToMatrix3d(w: number, h: number, q: QuadPx): string {
  const t = general2DProjection(
    0, 0, q.tl.x, q.tl.y,
    w, 0, q.tr.x, q.tr.y,
    0, h, q.bl.x, q.bl.y,
    w, h, q.br.x, q.br.y,
  );
  for (let i = 0; i < 9; i++) t[i] = t[i] / t[8];
  const m = [
    t[0], t[3], 0, t[6],
    t[1], t[4], 0, t[7],
    0, 0, 1, 0,
    t[2], t[5], 0, t[8],
  ];
  return `matrix3d(${m.join(",")})`;
}

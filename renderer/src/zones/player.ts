import type { OverlayTarget, ResolvedItem, ResolvedPlaylist } from "./protocol";

// ZonePlayer — двухбуферный проигрыватель плейлиста зоны с hot-swap кроссфейдом (§5.3).
// Инвариант: src никогда не меняется на ВИДИМОМ элементе — новый ассет грузится в
// скрытый слот, по готовности (onload/canplaythrough) делается кроссфейд по opacity.
export class ZonePlayer {
  private slots: [HTMLDivElement, HTMLDivElement];
  private active = 0; // индекс видимого слота
  private playlist: ResolvedPlaylist | null = null;
  private index = 0;
  private advanceTimer: number | null = null;
  private genId = 0; // защита от гонок при быстрой смене плейлиста
  private readonly fadeMs: number;

  // status: assetId, ok, slotIndex (позиция в плейлисте), фактическая длительность, overlayAssetId (spec_5).
  onStatus?: (assetId: string, ok: boolean, slotIndex: number, durSec: number, overlayAssetId: string) => void;
  onError?: (message: string) => void;
  // Оверлей текущего элемента (parent управляет альфа-слоем). "" = нет оверлея.
  onOverlay?: (overlayAssetId: string, target: OverlayTarget) => void;

  constructor(root: HTMLElement, fadeMs = 600) {
    this.fadeMs = fadeMs;
    this.slots = [this.makeSlot(), this.makeSlot()];
    this.slots[0].style.opacity = "1";
    root.append(this.slots[0], this.slots[1]);
  }

  private makeSlot(): HTMLDivElement {
    const d = document.createElement("div");
    d.style.cssText =
      `position:absolute;inset:0;opacity:0;transition:opacity ${this.fadeMs}ms ease;` +
      `will-change:opacity;background:#000;`;
    return d;
  }

  // Применить новый плейлист зоны (команда setZonePlaylist).
  setPlaylist(pl: ResolvedPlaylist): void {
    this.playlist = pl;
    this.index = 0;
    this.genId++;
    this.clearTimer();
    if (!pl.items.length) {
      this.fadeToBlank();
      this.onOverlay?.("", "ad_overlay"); // пустой плейлист — снять оверлей
      return;
    }
    void this.showCurrent();
  }

  // Принудительный свап на конкретный ассет (команда swapZone).
  swapTo(assetId: string): void {
    if (!this.playlist) return;
    const i = this.playlist.items.findIndex((it) => it.assetId === assetId);
    if (i < 0) return;
    this.index = i;
    this.genId++;
    this.clearTimer();
    void this.showCurrent();
  }

  private async showCurrent(): Promise<void> {
    const pl = this.playlist;
    if (!pl || !pl.items.length) return;
    const myGen = this.genId;
    const item = pl.items[this.index];

    let el: HTMLImageElement | HTMLVideoElement;
    try {
      el = await this.loadMedia(item);
    } catch (e) {
      this.onError?.(`load failed: ${item.assetId} (${(e as Error).message})`);
      // не зацикливаемся: подождём и перейдём к следующему
      this.scheduleAdvance(3, myGen);
      return;
    }
    if (myGen !== this.genId) return; // плейлист сменился пока грузили — отменяем

    // Кроссфейд в скрытый слот.
    const next = 1 - this.active;
    const hidden = this.slots[next];
    const prev = this.slots[this.active];
    hidden.replaceChildren(el);
    // двойной rAF — гарантируем применение начального состояния перед transition
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        if (myGen !== this.genId) return;
        hidden.style.opacity = "1";
        prev.style.opacity = "0";
      });
    });
    this.active = next;

    // очистка старого слота после фейда
    window.setTimeout(() => {
      if (myGen === this.genId) prev.replaceChildren();
    }, this.fadeMs + 50);

    // Фактическая длительность показа (для аналитики и расписания).
    let playDur: number;
    if (el instanceof HTMLVideoElement) {
      playDur = item.durSec > 0 ? item.durSec : Math.ceil(el.duration || 0);
    } else {
      playDur = item.durSec > 0 ? item.durSec : 8; // дефолт для картинок/виджетов
    }

    this.onStatus?.(item.assetId, true, this.index, playDur, item.overlayAssetId || "");
    // Оверлей этого элемента: parent покажет/спрячет нужный слой.
    this.onOverlay?.(item.overlayAssetId || "", item.overlayTarget || "ad_overlay");

    // расписание перехода к следующему
    if (el instanceof HTMLVideoElement) {
      el.onended = () => {
        if (myGen === this.genId) this.advance(myGen);
      };
      // страховка: если видео не выстрелит ended — по длине+1с
      if (playDur > 0) this.scheduleAdvance(playDur + 1, myGen);
    } else {
      this.scheduleAdvance(playDur, myGen);
    }
  }

  private loadMedia(item: ResolvedItem): Promise<HTMLImageElement | HTMLVideoElement> {
    return new Promise((resolve, reject) => {
      if (item.kind === "video" || item.kind === "alpha_video") {
        const v = document.createElement("video");
        v.muted = true;
        v.autoplay = true;
        v.loop = false;
        v.playsInline = true;
        v.preload = "auto";
        v.style.cssText = `width:100%;height:100%;object-fit:${item.fit};display:block;`;
        v.oncanplaythrough = () => resolve(v);
        v.onerror = () => reject(new Error("video error"));
        v.src = item.url;
        void v.play().catch(() => {/* autoplay-политика — игнор, oncanplaythrough всё равно сработает */});
      } else {
        const img = new Image();
        img.style.cssText = `width:100%;height:100%;object-fit:${item.fit};display:block;`;
        img.onload = () => resolve(img);
        img.onerror = () => reject(new Error("image error"));
        img.src = item.url;
      }
    });
  }

  private advance(gen: number): void {
    if (gen !== this.genId) return;
    const pl = this.playlist;
    if (!pl || !pl.items.length) return;
    const last = this.index >= pl.items.length - 1;
    if (last && !pl.loop) return; // конец без зацикливания — стоп на последнем
    this.index = last ? 0 : this.index + 1;
    void this.showCurrent();
  }

  private scheduleAdvance(sec: number, gen: number): void {
    this.clearTimer();
    this.advanceTimer = window.setTimeout(() => this.advance(gen), sec * 1000);
  }

  private fadeToBlank(): void {
    this.slots[this.active].style.opacity = "0";
    window.setTimeout(() => this.slots.forEach((s) => s.replaceChildren()), this.fadeMs + 50);
  }

  private clearTimer(): void {
    if (this.advanceTimer !== null) {
      clearTimeout(this.advanceTimer);
      this.advanceTimer = null;
    }
  }
}

import type { MediaKind, ResolvedAlphaInstance, ResolvedFit, ResolvedItem, ResolvedPlaylist } from "./protocol";
import { freshTempFor, nowMinutes, selectByTemp, selectByTime } from "./widget";

// Источник медиа для загрузки: URL уже выбранной версии + тип + вписывание.
interface MediaSource {
  url: string;
  kind: MediaKind;
  fit: ResolvedFit;
}

// Выбранная база с атрибуцией (spec_13 §9.4, spec_15 §10): что реально играет —
// asset_id сыгравшего ролика (версия/окно виджета) + ярлык окна (для отчёта).
interface ChosenBase extends MediaSource {
  assetId: string;
  label: string;
  tempC: number | null; // t° на момент показа для температурного виджета (§10); null иначе
}

// ZonePlayer — двухбуферный проигрыватель плейлиста зоны с hot-swap кроссфейдом (§5.3).
// Инвариант: src никогда не меняется на ВИДИМОМ элементе — новый ассет грузится в
// скрытый слот, по готовности (onload/canplaythrough) делается кроссфейд по opacity.
// Креатив v2 (spec_13 §5): держит счётчик цикла; версия базы и каждого альфа-слоя
// выбирается как versions[cycle % n]; цикл инкрементится на заворачивании плейлиста.
export class ZonePlayer {
  private slots: [HTMLDivElement, HTMLDivElement];
  private active = 0; // индекс видимого слота
  private playlist: ResolvedPlaylist | null = null;
  private index = 0;
  private cycle = 0; // номер прохода плейлиста (spec_13 §5): выбор версий по cycle % n
  private advanceTimer: number | null = null;
  private genId = 0; // защита от гонок при быстрой смене плейлиста
  private readonly fadeMs: number;

  // status: assetId, ok, slotIndex (позиция в плейлисте), фактическая длительность, overlayAssetId (spec_5).
  // assetId — реально сыгравший ролик (версия/окно/порог виджета, §9.4/§14.8/§15.10);
  // playedLabel — ярлык окна/порога ("" если нет); playedTempC — t° на момент показа
  // для температурного виджета (null иначе).
  onStatus?: (assetId: string, ok: boolean, slotIndex: number, durSec: number, overlayAssetId: string, playedLabel: string, playedTempC: number | null) => void;
  onError?: (message: string) => void;
  // Альфа-слои текущего креатива с выбранными по циклу версиями (parent их рисует).
  // [] = снять альфу.
  onAlpha?: (instances: ResolvedAlphaInstance[]) => void;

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
    this.cycle = 0; // новый набор/день — счётчик цикла с нуля (spec_13 §5, не персистим)
    this.genId++;
    this.clearTimer();
    if (!pl.items.length) {
      this.fadeToBlank();
      this.onAlpha?.([]); // пустой плейлист — снять альфу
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
    const base = this.currentBase(item);

    let el: HTMLImageElement | HTMLVideoElement;
    try {
      el = await this.loadMedia(base);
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

    this.onStatus?.(base.assetId, true, this.index, playDur, item.overlayAssetId || "", base.label, base.tempC);
    // Альфа-слои этого креатива на текущий цикл: parent их рисует поверх зон (§9).
    this.onAlpha?.(this.currentAlpha(item));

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

  private loadMedia(src: MediaSource): Promise<HTMLImageElement | HTMLVideoElement> {
    return new Promise((resolve, reject) => {
      if (src.kind === "video" || src.kind === "alpha_video") {
        const v = document.createElement("video");
        v.muted = true;
        v.autoplay = true;
        v.loop = false;
        v.playsInline = true;
        v.preload = "auto";
        v.style.cssText = `width:100%;height:100%;object-fit:${src.fit};display:block;`;
        v.oncanplaythrough = () => resolve(v);
        v.onerror = () => reject(new Error("video error"));
        v.src = src.url;
        void v.play().catch(() => {/* autoplay-политика — игнор, oncanplaythrough всё равно сработает */});
      } else {
        const img = new Image();
        img.style.cssText = `width:100%;height:100%;object-fit:${src.fit};display:block;`;
        img.onload = () => resolve(img);
        img.onerror = () => reject(new Error("image error"));
        img.src = src.url;
      }
    });
  }

  // currentBase — базовый ролик слота на текущий вход (spec_13 §5, spec_15 §7).
  // Внешняя ось — ротация: версия = baseVersions[cycle % n]. Внутренняя ось — виджет
  // версии: если задан, выбираем ролик по сигналу (time_of_day — по местному времени),
  // вне окон/без виджета → базовый ролик версии. Оценка — при входе в слот (не рвём
  // текущий показ). Пусто → legacy url/kind (фолбэк §8.3).
  private currentBase(item: ResolvedItem): ChosenBase {
    const vs = item.baseVersions;
    if (vs && vs.length) {
      const v = vs[this.cycle % vs.length];
      if (v.widget?.type === "time_of_day") {
        const pick = selectByTime(v.widget, nowMinutes(v.widget.timeOfDay?.tz));
        if (pick) return { url: pick.url, kind: pick.kind, fit: item.fit, assetId: pick.assetId, label: pick.label ?? "", tempC: null };
      } else if (v.widget?.type === "temperature") {
        // t° фиксируем для атрибуции (§10) вне зависимости от того, попали ли в порог.
        const tempC = freshTempFor(v.widget);
        const pick = selectByTemp(v.widget);
        if (pick) return { url: pick.url, kind: pick.kind, fit: item.fit, assetId: pick.assetId, label: pick.label ?? "", tempC };
        return { url: v.url, kind: v.kind, fit: item.fit, assetId: v.assetId, label: "", tempC };
      }
      return { url: v.url, kind: v.kind, fit: item.fit, assetId: v.assetId, label: "", tempC: null };
    }
    return { url: item.url, kind: item.kind, fit: item.fit, assetId: item.assetId, label: "", tempC: null };
  }

  // currentAlpha — альфа-слои креатива с выбранной по циклу версией каждого слоя
  // (spec_13 §5): layer.versions[cycle % m]. Ось версий независима на слой.
  private currentAlpha(item: ResolvedItem): ResolvedAlphaInstance[] {
    const out: ResolvedAlphaInstance[] = [];
    for (const l of item.alpha ?? []) {
      if (!l.versions.length) continue;
      const v = l.versions[this.cycle % l.versions.length];
      out.push({ placement: l.placement, regions: l.regions, url: v.url, kind: v.kind });
    }
    return out;
  }

  private advance(gen: number): void {
    if (gen !== this.genId) return;
    const pl = this.playlist;
    if (!pl || !pl.items.length) return;
    const last = this.index >= pl.items.length - 1;
    if (last && !pl.loop) return; // конец без зацикливания — стоп на последнем
    if (last) this.cycle++; // заворачивание плейлиста → следующий цикл (spec_13 §5)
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

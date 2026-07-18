// Analytics — трекинг показов (proof-of-play, spec_5): на каждый показ элемента
// регистрирует событие на backend, снимает до 3 скриншотов всего экрана и
// отмечает конец показа. Скриншоты делает переданный capture().

export interface PlayInfo {
  zoneId: string;
  playlistId: string;
  slotIndex: number;
  assetId: string;
  overlayAssetId: string;
  durSec: number;
  playedLabel?: string; // ярлык окна/порога виджета (spec_14/15 §10)
  playedTempC?: number | null; // t° на момент показа (spec_14 §8)
}

interface Config {
  shotWidth: number;
  sampleEveryN: number;
}

interface ActivePlay {
  eventId: string;
  startedAt: number;
  timers: number[];
}

export class Analytics {
  private capture: (shotWidth: number) => Promise<Blob | null>;
  private cfg: Config = { shotWidth: 640, sampleEveryN: 1 };
  private active = new Map<string, ActivePlay>(); // зона → текущий показ
  private playCount = 0;

  constructor(capture: (shotWidth: number) => Promise<Blob | null>) {
    this.capture = capture;
  }

  async init(): Promise<void> {
    try {
      const r = await fetch("/api/analytics/config");
      if (r.ok) {
        const c = await r.json();
        if (c && typeof c.shotWidth === "number") this.cfg.shotWidth = c.shotWidth;
        if (c && typeof c.sampleEveryN === "number") this.cfg.sampleEveryN = c.sampleEveryN;
      }
    } catch {
      /* дефолты */
    }
  }

  // onPlay вызывается parent'ом на каждую смену элемента в зоне-плейлисте.
  async onPlay(info: PlayInfo): Promise<void> {
    this.endZone(info.zoneId); // закрыть предыдущий показ этой зоны

    const startedAt = Date.now();
    this.playCount++;
    const everyN = this.cfg.sampleEveryN >= 1 ? this.cfg.sampleEveryN : 1;
    const takeShots = this.playCount % everyN === 0;

    let eventId = "";
    try {
      const r = await fetch("/api/analytics/play", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          zoneId: info.zoneId,
          playlistId: info.playlistId,
          slotIndex: info.slotIndex,
          assetId: info.assetId,
          overlayAssetId: info.overlayAssetId,
          startedAt: new Date(startedAt).toISOString(),
          durationS: info.durSec,
          playedLabel: info.playedLabel ?? "",
          playedTempC: info.playedTempC ?? null,
        }),
      });
      if (r.ok) eventId = (await r.json()).eventId;
    } catch (e) {
      console.warn("[ledcast] analytics play failed", e);
      return;
    }
    if (!eventId) return;

    const timers: number[] = [];
    this.active.set(info.zoneId, { eventId, startedAt, timers });
    if (takeShots) this.schedule(eventId, info.durSec, timers);
  }

  // schedule — три фазы скриншотов с таймингами spec_5 §6 (правила коротких роликов).
  private schedule(eventId: string, dur: number, timers: number[]): void {
    const phases: Array<{ phase: string; at: number }> = [];
    if (dur > 4) phases.push({ phase: "start", at: 3 });
    phases.push({ phase: "middle", at: Math.max(0, dur / 2) });
    if (dur > 6) phases.push({ phase: "end", at: dur - 3 });

    const seenAt = new Set<number>();
    for (const p of phases) {
      const at = Math.round(p.at * 10) / 10;
      if (seenAt.has(at)) continue; // дубликаты по времени схлопываем
      seenAt.add(at);
      timers.push(window.setTimeout(() => void this.shoot(eventId, p.phase), at * 1000));
    }
  }

  private async shoot(eventId: string, phase: string): Promise<void> {
    let blob: Blob | null = null;
    try {
      blob = await this.capture(this.cfg.shotWidth);
    } catch (e) {
      console.warn("[ledcast] capture failed", e);
    }
    if (!blob) return;
    const fd = new FormData();
    fd.append("phase", phase);
    fd.append("image", blob, `${phase}.jpg`);
    try {
      await fetch(`/api/analytics/play/${eventId}/shot`, { method: "POST", body: fd });
    } catch (e) {
      console.warn("[ledcast] analytics shot failed", e);
    }
  }

  private endZone(zoneId: string): void {
    const cur = this.active.get(zoneId);
    if (!cur) return;
    this.active.delete(zoneId);
    for (const t of cur.timers) clearTimeout(t);
    const durationS = (Date.now() - cur.startedAt) / 1000;
    try {
      void fetch(`/api/analytics/play/${cur.eventId}/end`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ endedAt: new Date().toISOString(), durationS }),
      });
    } catch {
      /* не критично */
    }
  }
}

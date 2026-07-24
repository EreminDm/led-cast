import type { Asset, Playlist, PlaylistBaseVersion, PlaylistItem, PlaylistWidget } from "./types";
import type {
  ResolvedAlpha,
  ResolvedBaseVersion,
  ResolvedFit,
  ResolvedItem,
  ResolvedPlaylist,
  ResolvedTempThreshold,
  ResolvedTimeSlot,
  ResolvedVersion,
  ResolvedWidget,
} from "./zones/protocol";

// AssetCatalog — кэш ассетов backend'а; резолвит assetId → URL/kind для зон.
// Renderer «тупой»: WS-плейлисты ссылаются на assetId, URL строим из каталога.
export class AssetCatalog {
  private byId = new Map<string, Asset>();

  async refresh(): Promise<void> {
    const res = await fetch("/api/assets");
    if (!res.ok) throw new Error(`GET /api/assets ${res.status}`);
    this.load(await res.json());
  }

  // load — заменить содержимое каталога набором ассетов. Единая точка входа для
  // refresh() и для тестов: позволяет проверить резолв/missingAssetIds без fetch
  // и DOM (запуск под голым Node).
  load(assets: Asset[]): void {
    this.byId = new Map(assets.map((a) => [a.id, a]));
  }

  get(id: string): Asset | undefined {
    return this.byId.get(id);
  }

  // URL медиа-файла ассета (root-absolute — корректно из iframe любой глубины).
  url(a: Asset): string {
    if (a.kind === "widget" && a.widgetUrl) return a.widgetUrl;
    return `/media/${a.path}`;
  }

  // Резолв одной версии (asset_id → URL/kind); null если ассета нет в каталоге.
  private resolveVersion(id: string): ResolvedVersion | null {
    const asset = this.byId.get(id);
    if (!asset) return null;
    return { assetId: asset.id, url: this.url(asset), kind: asset.kind };
  }

  private resolveVersions(ids?: string[]): ResolvedVersion[] {
    const out: ResolvedVersion[] = [];
    for (const id of ids ?? []) {
      const v = this.resolveVersion(id);
      if (v) out.push(v);
    }
    return out;
  }

  // Резолв виджета версии (spec_14/15 §5): ассеты окон/порогов → URL/kind; ассеты
  // без файла в каталоге выпадают; виджет без слотов → undefined (версия обычная).
  private resolveWidget(w?: PlaylistWidget): ResolvedWidget | undefined {
    if (!w) return undefined;
    if (w.type === "time_of_day" && w.timeOfDay) {
      const slots: ResolvedTimeSlot[] = [];
      for (const s of w.timeOfDay.slots) {
        const a = this.byId.get(s.assetId);
        if (!a) continue;
        slots.push({ fromMin: s.fromMin, toMin: s.toMin, url: this.url(a), kind: a.kind, assetId: a.id, label: s.label });
      }
      if (!slots.length) return undefined;
      return { type: w.type, timeOfDay: { tz: w.timeOfDay.tz, slots } };
    }
    if (w.type === "temperature" && w.temperature) {
      const thresholds: ResolvedTempThreshold[] = [];
      for (const t of w.temperature.thresholds) {
        const a = this.byId.get(t.assetId);
        if (!a) continue;
        thresholds.push({ atOrAboveC: t.atOrAboveC, url: this.url(a), kind: a.kind, assetId: a.id, label: t.label });
      }
      if (!thresholds.length) return undefined;
      return {
        type: w.type,
        temperature: {
          citySource: w.temperature.citySource,
          fixedCity: w.temperature.fixedCity,
          thresholds,
          staleAfterMin: w.temperature.staleAfterMin,
          hysteresisC: w.temperature.hysteresisC,
        },
      };
    }
    return undefined;
  }

  // Резолв версий базы (spec_13 §5, spec_15 §5): базовый ролик версии + опц. виджет.
  private resolveBaseVersions(vs?: PlaylistBaseVersion[]): ResolvedBaseVersion[] {
    const out: ResolvedBaseVersion[] = [];
    for (const v of vs ?? []) {
      const a = this.byId.get(v.assetId);
      if (!a) continue;
      out.push({ assetId: a.id, url: this.url(a), kind: a.kind, widget: this.resolveWidget(v.widget) });
    }
    return out;
  }

  resolveItem(item: PlaylistItem): ResolvedItem | null {
    const a = this.byId.get(item.assetId);
    if (!a) return null;
    const fit: ResolvedFit = item.fit === "contain" ? "contain" : "cover";

    // Версии базы (spec_13 §5) — ротация по циклам; пусто → фолбэк на url/kind (§8.3).
    // spec_15 §5: каждая версия может нести виджет (селектор ролика по сигналу).
    const baseVersions = this.resolveBaseVersions(item.baseVersions);

    // Альфа-слои v2; если их нет, но задан legacy-overlay — синтезируем один слой
    // (adzone/fullscreen по overlayTarget), чтобы был единый путь рендера (§6.1a).
    const alpha: ResolvedAlpha[] = [];
    if (item.alpha && item.alpha.length) {
      for (const l of item.alpha) {
        const versions = this.resolveVersions(l.versions);
        if (!versions.length) continue; // ни одной версии в каталоге — слой пропускаем (§9.5)
        alpha.push({ placement: l.placement, regions: l.regions, versions });
      }
    } else if (item.overlay) {
      const v = this.resolveVersion(item.overlay);
      if (v) alpha.push({ placement: item.overlayTarget === "fullscreen" ? "fullscreen" : "adzone", versions: [v] });
    }

    return {
      assetId: a.id,
      url: this.url(a),
      kind: a.kind,
      fit,
      durSec: item.durSec,
      widgetUrl: a.widgetUrl || undefined,
      overlayAssetId: item.overlay || "",
      overlayTarget: item.overlayTarget === "fullscreen" ? "fullscreen" : "ad_overlay",
      baseVersions: baseVersions.length ? baseVersions : undefined,
      alpha: alpha.length ? alpha : undefined,
    };
  }

  resolvePlaylist(pl: Playlist): ResolvedPlaylist {
    const items: ResolvedItem[] = [];
    for (const it of pl.items) {
      const r = this.resolveItem(it);
      if (r) items.push(r);
      else console.warn("[ledcast] unknown asset in playlist:", it.assetId);
    }
    return { id: pl.id, loop: pl.loop, items };
  }

  // missingAssetIds — asset_id из плейлиста, которых нет в каталоге (пусто =
  // каталог полон и плейлист резолвится без потерь).
  missingAssetIds(pl: Playlist): string[] {
    return playlistAssetIds(pl).filter((id) => !this.byId.has(id));
  }
}

// playlistAssetIds — ВСЕ asset_id, на которые ссылается плейлист: сам элемент,
// legacy-оверлей, версии базы (spec_13 §5), окна/пороги виджета внутри версии
// (spec_14/15 §5) и версии альфа-слоёв (§6).
//
// Полнота здесь критична. resolve* молча выкидывают незнакомый каталогу ассет, а
// по числу items пропажу не видно, когда ассет — не сам элемент, а ВЕРСИЯ внутри
// него: элемент всё равно резолвится по первой версии, счётчик сходится. Именно
// так вторая версия ролика, докачанная уже после загрузки страницы, выпадала
// навсегда. Пропусти здесь любую ветку ссылок — и та же тихая потеря вернётся,
// поэтому список закреплён отдельным .check.ts.
export function playlistAssetIds(pl: Playlist): string[] {
  const ids: string[] = [];
  const push = (id?: string) => {
    if (id) ids.push(id);
  };
  const widgetAssets = (w?: PlaylistWidget) => {
    for (const s of w?.timeOfDay?.slots ?? []) push(s.assetId);
    for (const t of w?.temperature?.thresholds ?? []) push(t.assetId);
  };
  for (const it of pl.items) {
    push(it.assetId);
    push(it.overlay);
    for (const v of it.baseVersions ?? []) {
      push(v.assetId);
      widgetAssets(v.widget);
    }
    for (const l of it.alpha ?? []) for (const id of l.versions) push(id);
  }
  return ids;
}

import type { Asset, Playlist, PlaylistItem } from "./types";
import type { ResolvedAlpha, ResolvedFit, ResolvedItem, ResolvedPlaylist, ResolvedVersion } from "./zones/protocol";

// AssetCatalog — кэш ассетов backend'а; резолвит assetId → URL/kind для зон.
// Renderer «тупой»: WS-плейлисты ссылаются на assetId, URL строим из каталога.
export class AssetCatalog {
  private byId = new Map<string, Asset>();

  async refresh(): Promise<void> {
    const res = await fetch("/api/assets");
    if (!res.ok) throw new Error(`GET /api/assets ${res.status}`);
    const assets: Asset[] = await res.json();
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

  resolveItem(item: PlaylistItem): ResolvedItem | null {
    const a = this.byId.get(item.assetId);
    if (!a) return null;
    const fit: ResolvedFit = item.fit === "contain" ? "contain" : "cover";

    // Версии базы (spec_13 §5) — ротация по циклам; пусто → фолбэк на url/kind (§8.3).
    const baseVersions = this.resolveVersions(item.baseVersions);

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
}

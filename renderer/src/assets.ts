import type { Asset, Playlist, PlaylistItem } from "./types";
import type { ResolvedFit, ResolvedItem, ResolvedPlaylist } from "./zones/protocol";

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

  resolveItem(item: PlaylistItem): ResolvedItem | null {
    const a = this.byId.get(item.assetId);
    if (!a) return null;
    const fit: ResolvedFit = item.fit === "contain" ? "contain" : "cover";
    return {
      assetId: a.id,
      url: this.url(a),
      kind: a.kind,
      fit,
      durSec: item.durSec,
      widgetUrl: a.widgetUrl || undefined,
      overlayAssetId: item.overlay || "",
      overlayTarget: item.overlayTarget === "fullscreen" ? "fullscreen" : "ad_overlay",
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

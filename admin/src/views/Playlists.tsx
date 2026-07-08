import { useEffect, useState } from "react";
import { api } from "../api";
import type { Asset, Partner, Playlist, PlaylistItem } from "../types";

const empty = (): Playlist => ({ id: "", loop: true, items: [] });

export function Playlists({
  playlists,
  assets,
  partners,
  onChange,
}: {
  playlists: Playlist[];
  assets: Asset[];
  partners: Partner[];
  onChange: () => void;
}) {
  const [draft, setDraft] = useState<Playlist>(empty());
  const [isNew, setIsNew] = useState(true);
  const [err, setErr] = useState("");

  useEffect(() => {
    // если редактируемый плейлист обновился извне — подхватываем
    if (!isNew) {
      const fresh = playlists.find((p) => p.id === draft.id);
      if (fresh) setDraft(structuredClone(fresh));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [playlists]);

  function edit(p: Playlist) {
    setDraft(structuredClone(p));
    setIsNew(false);
    setErr("");
  }
  function create() {
    setDraft(empty());
    setIsNew(true);
    setErr("");
  }
  function setItem(i: number, patch: Partial<PlaylistItem>) {
    setDraft((d) => ({ ...d, items: d.items.map((it, j) => (j === i ? { ...it, ...patch } : it)) }));
  }
  function move(i: number, dir: -1 | 1) {
    setDraft((d) => {
      const items = [...d.items];
      const j = i + dir;
      if (j < 0 || j >= items.length) return d;
      [items[i], items[j]] = [items[j], items[i]];
      return { ...d, items };
    });
  }
  function addItem() {
    const first = assets[0];
    setDraft((d) => ({
      ...d,
      items: [...d.items, { assetId: first?.id ?? "", durSec: 5, fit: "cover", overlay: "", overlayTarget: "ad_overlay" }],
    }));
  }
  async function save() {
    if (!draft.id.trim()) {
      setErr("нужен id плейлиста");
      return;
    }
    try {
      await api.savePlaylist(draft);
      setIsNew(false);
      onChange();
    } catch (e) {
      setErr(String(e));
    }
  }

  return (
    <div className="grid gap-5 lg:grid-cols-[260px_1fr]">
      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <div className="flex items-center mb-3">
          <h2 className="text-sm font-semibold text-white/80">Плейлисты</h2>
          <button className="btn-sky ml-auto" onClick={create}>
            + новый
          </button>
        </div>
        <ul className="space-y-1">
          {playlists.map((p) => (
            <li key={p.id}>
              <button
                onClick={() => edit(p)}
                className={`w-full text-left px-2 py-1.5 rounded text-sm ${
                  !isNew && draft.id === p.id ? "bg-sky-700/50" : "hover:bg-white/10"
                }`}
              >
                {p.id} <span className="text-white/40">({p.items.length})</span>
              </button>
            </li>
          ))}
        </ul>
      </section>

      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <div className="flex items-center gap-3 mb-4">
          <input
            className="input w-48"
            placeholder="id плейлиста"
            value={draft.id}
            disabled={!isNew}
            onChange={(e) => setDraft({ ...draft, id: e.target.value })}
          />
          <label className="flex items-center gap-2 text-sm text-white/70">
            <input type="checkbox" checked={draft.loop} onChange={(e) => setDraft({ ...draft, loop: e.target.checked })} />
            loop
          </label>
          <button className="btn-sky ml-auto" onClick={save}>
            Сохранить
          </button>
        </div>

        <div className="space-y-2">
          {draft.items.map((it, i) => {
            const overlayAssets = assets.filter((a) => a.kind === "alpha_video" || a.kind === "image");
            return (
              <div key={i} className="bg-white/5 rounded p-2 space-y-2">
                {/* основной контент */}
                <div className="flex items-center gap-2 text-sm">
                  <span className="text-white/40 w-5">{i + 1}</span>
                  <select className="input flex-1" value={it.assetId} onChange={(e) => setItem(i, { assetId: e.target.value })}>
                    {assets.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.kind}: {a.id}
                      </option>
                    ))}
                  </select>
                  <input
                    type="number"
                    className="input w-20"
                    title="durSec (0 = длина видео)"
                    value={it.durSec}
                    onChange={(e) => setItem(i, { durSec: Number(e.target.value) })}
                  />
                  <select className="input w-24" value={it.fit} onChange={(e) => setItem(i, { fit: e.target.value as "cover" | "contain" })}>
                    <option value="cover">cover</option>
                    <option value="contain">contain</option>
                  </select>
                  <button className="btn-ghost" onClick={() => move(i, -1)}>↑</button>
                  <button className="btn-ghost" onClick={() => move(i, 1)}>↓</button>
                  <button
                    className="btn-ghost hover:bg-red-900/40"
                    onClick={() => setDraft((d) => ({ ...d, items: d.items.filter((_, j) => j !== i) }))}
                  >
                    ✕
                  </button>
                </div>
                {/* альфа-оверлей (играет одновременно) */}
                <div className="flex items-center gap-2 text-xs pl-7">
                  <span className="text-white/50 w-20">α-оверлей</span>
                  <select
                    className="input flex-1"
                    value={it.overlay ?? ""}
                    onChange={(e) => setItem(i, { overlay: e.target.value })}
                  >
                    <option value="">— нет —</option>
                    {overlayAssets.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.kind}: {a.id}
                      </option>
                    ))}
                  </select>
                  <select
                    className="input w-44"
                    value={it.overlayTarget ?? "ad_overlay"}
                    disabled={!it.overlay}
                    title="куда показывать оверлей"
                    onChange={(e) => setItem(i, { overlayTarget: e.target.value as "ad_overlay" | "fullscreen" })}
                  >
                    <option value="ad_overlay">над зоной рекламы</option>
                    <option value="fullscreen">на весь экран</option>
                  </select>
                </div>
                {/* рекламная атрибуция слота (spec_5) */}
                <div className="flex items-center gap-2 text-xs pl-7">
                  <span className="text-white/50 w-20">реклама</span>
                  <select
                    className="input flex-1"
                    title="партнёр (для share of voice)"
                    value={it.partnerId ?? ""}
                    onChange={(e) => setItem(i, { partnerId: e.target.value })}
                  >
                    <option value="">— без партнёра —</option>
                    {partners.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                  <input
                    className="input w-32"
                    placeholder="id креатива"
                    title="id креатива"
                    value={it.creativeId ?? ""}
                    onChange={(e) => setItem(i, { creativeId: e.target.value })}
                  />
                  <input
                    className="input w-32"
                    placeholder="контракт-слот"
                    title="id контрактного слота"
                    value={it.contractSlotId ?? ""}
                    onChange={(e) => setItem(i, { contractSlotId: e.target.value })}
                  />
                </div>
              </div>
            );
          })}
          {draft.items.length === 0 && <p className="text-white/40 text-sm">пусто — добавьте элемент</p>}
        </div>
        <button className="btn-ghost mt-3" onClick={addItem} disabled={assets.length === 0}>
          + элемент
        </button>
        {err && <p className="text-red-300 text-xs mt-2">{err}</p>}
      </section>
    </div>
  );
}

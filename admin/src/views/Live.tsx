import { useState, type ReactNode } from "react";
import { api } from "../api";
import type { Asset, Composition, Layer, Playlist, Status } from "../types";

export function Live({
  comp,
  playlists,
  assets,
  status,
  onChange,
}: {
  comp: Composition;
  playlists: Playlist[];
  assets: Asset[];
  status: Status | null;
  onChange: () => void;
}) {
  return (
    <div className="grid gap-5 lg:grid-cols-2">
      <Panel title={`Зоны — ${comp.name}`}>
        <div className="space-y-2">
          {comp.zones.map((z) => (
            <div key={z.id} className="flex items-center gap-3 text-sm">
              <span className="w-24 text-white/60">{z.kind}</span>
              <span className="w-36 truncate text-white/40">{z.id}</span>
              <select
                className="bg-white/10 rounded px-2 py-1 flex-1"
                value={z.playlist}
                onChange={async (e) => {
                  await api.setZonePlaylist(z.id, e.target.value);
                  onChange();
                }}
              >
                <option value="">— нет —</option>
                {playlists.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.id} ({p.items.length})
                  </option>
                ))}
              </select>
            </div>
          ))}
        </div>
      </Panel>

      <Panel title="Слои">
        <div className="space-y-3">
          {comp.layers.map((l) => (
            <LayerRow key={l.id} layer={l} assets={assets} onChange={onChange} />
          ))}
        </div>
      </Panel>

      <Panel title="Тейковер (fullscreen поверх расписания)">
        <Takeover assets={assets} onChange={onChange} />
      </Panel>

      <Panel title="Статус рендерера">
        <RendererStatus status={status} />
      </Panel>
    </div>
  );
}

function LayerRow({ layer, assets, onChange }: { layer: Layer; assets: Asset[]; onChange: () => void }) {
  const [op, setOp] = useState(layer.opacity);
  return (
    <div className="rounded-lg bg-white/5 p-3">
      <div className="flex items-center gap-2 mb-2">
        <span className={`inline-block w-2 h-2 rounded-full ${layer.visible ? "bg-green-400" : "bg-white/30"}`} />
        <span className="font-medium text-sm">{layer.kind}</span>
        <span className="text-white/40 text-xs truncate">{layer.id}</span>
        <div className="ml-auto flex gap-1">
          <button className="btn-sky" onClick={async () => (await api.showLayer(layer.id), onChange())}>
            Показать
          </button>
          <button className="btn-ghost" onClick={async () => (await api.hideLayer(layer.id), onChange())}>
            Скрыть
          </button>
        </div>
      </div>
      <div className="flex items-center gap-3 text-xs">
        <label className="text-white/60">source</label>
        <select
          className="bg-white/10 rounded px-2 py-1 flex-1"
          value={layer.source}
          onChange={async (e) => (await api.patchLayer(layer.id, { source: e.target.value }), onChange())}
        >
          <option value="">— затемнение (translucent) —</option>
          {assets.map((a) => (
            <option key={a.id} value={a.id}>
              {a.kind}: {a.id}
            </option>
          ))}
        </select>
      </div>
      <div className="flex items-center gap-3 text-xs mt-2">
        <label className="text-white/60">opacity</label>
        <input
          type="range"
          min={0}
          max={1}
          step={0.05}
          value={op}
          onChange={(e) => setOp(Number(e.target.value))}
          onMouseUp={() => api.patchLayer(layer.id, { opacity: op }).then(onChange)}
          className="flex-1"
        />
        <span className="w-10 text-right tabular-nums">{op.toFixed(2)}</span>
      </div>
    </div>
  );
}

function Takeover({ assets, onChange }: { assets: Asset[]; onChange: () => void }) {
  const [source, setSource] = useState("");
  const [opacity, setOpacity] = useState(1);
  return (
    <div className="space-y-3 text-sm">
      <div className="flex items-center gap-3">
        <label className="text-white/60 w-16">source</label>
        <select className="bg-white/10 rounded px-2 py-1 flex-1" value={source} onChange={(e) => setSource(e.target.value)}>
          <option value="">— затемнение —</option>
          {assets.map((a) => (
            <option key={a.id} value={a.id}>
              {a.kind}: {a.id}
            </option>
          ))}
        </select>
      </div>
      <div className="flex items-center gap-3">
        <label className="text-white/60 w-16">opacity</label>
        <input type="range" min={0} max={1} step={0.05} value={opacity} onChange={(e) => setOpacity(Number(e.target.value))} className="flex-1" />
        <span className="w-10 text-right tabular-nums">{opacity.toFixed(2)}</span>
      </div>
      <div className="flex gap-2">
        <button
          className="btn-sky"
          onClick={async () => (await api.takeover({ source: source || undefined, opacity, transition: { kind: "fade", durMs: 400 } }), onChange())}
        >
          Тейковер
        </button>
        <button className="btn-ghost" onClick={async () => (await api.takeoverClear(), onChange())}>
          Снять
        </button>
      </div>
    </div>
  );
}

function RendererStatus({ status }: { status: Status | null }) {
  if (!status) return <p className="text-white/50 text-sm">нет данных</p>;
  const r = { ...status.renderer, zones: status.renderer.zones ?? {}, errors: status.renderer.errors ?? [] };
  return (
    <div className="text-sm space-y-2">
      <div className="text-white/70">
        clients: {r.clients} · активная композиция: <b>{status.compositionId}</b>
      </div>
      <div className="space-y-1">
        {Object.entries(r.zones).length === 0 && <p className="text-white/40">зоны не репортили статус</p>}
        {Object.entries(r.zones).map(([zid, z]) => (
          <div key={zid} className="flex items-center gap-2 text-xs">
            <span className={`inline-block w-2 h-2 rounded-full ${z.ok ? "bg-green-400" : "bg-red-500"}`} />
            <span className="w-36 text-white/60">{zid}</span>
            <span className="text-white/40 truncate">{z.playingAssetId || "—"}</span>
          </div>
        ))}
      </div>
      {r.errors.length > 0 && (
        <div className="mt-2">
          <p className="text-white/50 text-xs mb-1">ошибки:</p>
          <ul className="text-red-300/80 text-xs space-y-0.5 max-h-24 overflow-auto">
            {r.errors.slice(-8).map((e, i) => (
              <li key={i}>{e}</li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}

function Panel({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
      <h2 className="text-sm font-semibold text-white/80 mb-3">{title}</h2>
      {children}
    </section>
  );
}

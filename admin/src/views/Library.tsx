import { useRef, useState } from "react";
import { api, mediaUrl } from "../api";
import type { Asset } from "../types";

export function Library({ assets, onChange }: { assets: Asset[]; onChange: () => void }) {
  const [kind, setKind] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const fileRef = useRef<HTMLInputElement>(null);

  async function doUpload(file: File) {
    setBusy(true);
    setErr("");
    try {
      await api.upload(file, kind);
      onChange();
      if (fileRef.current) fileRef.current.value = "";
    } catch (e) {
      setErr(String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-4">
      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <h2 className="text-sm font-semibold text-white/80 mb-3">Загрузка ассета</h2>
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <input
            ref={fileRef}
            type="file"
            className="text-white/70"
            onChange={(e) => e.target.files?.[0] && doUpload(e.target.files[0])}
            disabled={busy}
          />
          <select className="input" value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">авто-детект</option>
            <option value="video">video → H.264</option>
            <option value="alpha_video">alpha_video → VP9-alpha</option>
            <option value="image">image</option>
          </select>
          {busy && <span className="text-sky-300">обработка через ffmpeg…</span>}
        </div>
        {err && <p className="text-red-300 text-xs mt-2">{err}</p>}
      </section>

      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <h2 className="text-sm font-semibold text-white/80 mb-3">Библиотека ({assets.length})</h2>
        <div className="grid gap-3 grid-cols-[repeat(auto-fill,minmax(150px,1fr))]">
          {assets.map((a) => (
            <div key={a.id} className="rounded-lg bg-white/5 overflow-hidden">
              <div className="aspect-video bg-black/40 flex items-center justify-center overflow-hidden">
                <img
                  src={mediaUrl(a.thumb || a.path)}
                  alt={a.id}
                  className="max-w-full max-h-full object-contain"
                  onError={(e) => (e.currentTarget.style.visibility = "hidden")}
                />
              </div>
              <div className="p-2 text-xs">
                <div className="flex items-center gap-1">
                  <span className="px-1.5 py-0.5 rounded bg-sky-900/60 text-sky-200">{a.kind}</span>
                  <span className="text-white/40 ml-auto">
                    {a.width}×{a.height}
                    {a.durationS > 0 && ` · ${a.durationS.toFixed(1)}s`}
                  </span>
                </div>
                <div className="text-white/50 truncate mt-1" title={a.id}>
                  {a.id}
                </div>
                <button
                  className="btn-ghost mt-2 w-full hover:bg-red-900/40"
                  onClick={async () => {
                    if (confirm(`Удалить ассет ${a.id}?`)) {
                      await api.deleteAsset(a.id);
                      onChange();
                    }
                  }}
                >
                  удалить
                </button>
              </div>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}

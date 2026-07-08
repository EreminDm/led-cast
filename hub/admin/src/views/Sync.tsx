import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import type { Player, RuntimeView, SyncState, SyncStatus } from "../types";

export function Sync({ players }: { players: Player[] }) {
  const [states, setStates] = useState<Record<string, SyncState>>({});
  const [runtime, setRuntime] = useState<Record<string, RuntimeView>>({});
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");

  const refresh = useCallback(async () => {
    try {
      const [sync, rt] = await Promise.all([api.listSync(), api.runtime()]);
      setStates(Object.fromEntries(sync.map((s) => [s.playerId, s])));
      setRuntime(Object.fromEntries(rt.map((r) => [r.playerId, r])));
    } catch (e) {
      setErr(String(e));
    }
  }, []);

  useEffect(() => {
    void refresh();
    const t = setInterval(refresh, 5000);
    return () => clearInterval(t);
  }, [refresh]);

  async function syncOne(id: string) {
    setBusy(id);
    setErr("");
    try {
      await api.syncPlayer(id);
    } catch (e) {
      setErr(String(e));
    }
    await refresh();
    setBusy("");
  }
  async function syncAll() {
    setBusy("*");
    setErr("");
    try {
      await api.syncAll();
    } catch (e) {
      setErr(String(e));
    }
    await refresh();
    setBusy("");
  }

  return (
    <section>
      <div className="flex items-center justify-between mb-3">
        <h2 className="text-sm font-semibold text-white/70">Раздача и рантайм парка ({players.length})</h2>
        <button className="btn-sky" disabled={busy === "*"} onClick={syncAll}>
          {busy === "*" ? "Раздаю…" : "Раздать push-парк"}
        </button>
      </div>
      {err && <div className="mb-3 text-xs text-rose-400 break-all">{err}</div>}
      <div className="overflow-x-auto rounded border border-white/10">
        <table className="w-full text-sm">
          <thead className="bg-white/5 text-white/50 text-xs">
            <tr>
              <th className="text-left px-3 py-2">Экран</th>
              <th className="text-left px-3 py-2">Режим</th>
              <th className="text-left px-3 py-2">Статус</th>
              <th className="text-left px-3 py-2">Играет</th>
              <th className="text-left px-3 py-2">Медиа</th>
              <th className="text-left px-3 py-2">Ревизия</th>
              <th className="text-left px-3 py-2">Обновлён</th>
              <th className="px-3 py-2"></th>
            </tr>
          </thead>
          <tbody>
            {players.map((p) => {
              const pull = (p.mode ?? "push") === "pull";
              const st = states[p.id];
              const rt = runtime[p.id];
              return (
                <tr key={p.id} className="border-t border-white/5">
                  <td className="px-3 py-2">
                    <div className="font-medium">{p.name}</div>
                    <div className="text-xs text-white/40">{p.id}</div>
                  </td>
                  <td className="px-3 py-2">
                    <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${pull ? "bg-violet-500/20 text-violet-300" : "bg-sky-500/20 text-sky-300"}`}>
                      {pull ? "pull" : "push"}
                    </span>
                  </td>
                  <td className="px-3 py-2">
                    {pull ? <OnlineBadge rt={rt} /> : <SyncBadge status={st?.status ?? "pending"} />}
                    {!pull && st?.reason && <div className="text-[11px] text-rose-300/80 max-w-xs break-words">{st.reason}</div>}
                  </td>
                  <td className="px-3 py-2 text-xs text-white/70">
                    {pull ? <PlayingCell rt={rt} /> : <span className="text-white/60">{st?.day || "—"} · {st?.items ?? 0} сл.</span>}
                  </td>
                  <td className="px-3 py-2">{pull ? <MediaCell rt={rt} /> : <span className="text-white/30">—</span>}</td>
                  <td className="px-3 py-2 font-mono text-[11px] text-white/50">
                    {pull ? (rt?.appliedRevision ? rt.appliedRevision.slice(0, 8) : "—") : "—"}
                  </td>
                  <td className="px-3 py-2 text-[11px] text-white/30">
                    {pull ? (rt ? `${fmtAge(rt.ageSec)} назад` : "нет репортов") : st?.updatedAt ? new Date(st.updatedAt).toLocaleString() : "—"}
                  </td>
                  <td className="px-3 py-2 text-right">
                    {pull ? (
                      <span className="text-[11px] text-white/30">сам тянет</span>
                    ) : (
                      <button className="btn-ghost" disabled={busy === p.id} onClick={() => syncOne(p.id)}>
                        {busy === p.id ? "…" : "Раздать"}
                      </button>
                    )}
                  </td>
                </tr>
              );
            })}
            {players.length === 0 && (
              <tr>
                <td colSpan={8} className="px-3 py-6 text-center text-white/30">
                  Нет экранов — добавьте на вкладке «Экраны».
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}

function OnlineBadge({ rt }: { rt?: RuntimeView }) {
  if (!rt) return <span className="px-2 py-0.5 rounded text-[11px] bg-white/10 text-white/40">—</span>;
  return (
    <span className={`px-2 py-0.5 rounded text-[11px] ${rt.online ? "bg-emerald-500/20 text-emerald-300" : "bg-rose-500/20 text-rose-300"}`}>
      {rt.online ? "online" : "offline"}
    </span>
  );
}

function PlayingCell({ rt }: { rt?: RuntimeView }) {
  if (!rt || !rt.playingDate) return <span className="text-white/30">—</span>;
  return (
    <div>
      <div className="flex items-center gap-1.5">
        <span className={`inline-block w-1.5 h-1.5 rounded-full ${rt.playingActive ? "bg-emerald-400" : "bg-white/25"}`} />
        <span className="text-white/80">{rt.playingDate}</span>
      </div>
      <div className="text-[11px] text-white/40">
        {rt.playingPlaylist || "—"} · {rt.playingItems} сл.{rt.playingActive ? "" : " (не играет)"}
      </div>
    </div>
  );
}

function MediaCell({ rt }: { rt?: RuntimeView }) {
  if (!rt || rt.mediaTotal === 0) return <span className="text-white/30">—</span>;
  const full = rt.mediaReady >= rt.mediaTotal;
  return (
    <div className="min-w-[6rem]">
      <div className="flex items-center justify-between text-[11px]">
        <span className={full ? "text-emerald-300" : "text-amber-300"}>
          {rt.mediaReady}/{rt.mediaTotal}
        </span>
        <span className="text-white/30">{rt.mediaPercent}%</span>
      </div>
      <div className="h-1 rounded bg-white/10 mt-1 overflow-hidden">
        <div className={`h-full ${full ? "bg-emerald-400" : "bg-amber-400"}`} style={{ width: `${rt.mediaPercent}%` }} />
      </div>
    </div>
  );
}

function fmtAge(sec: number): string {
  if (sec < 60) return `${sec}с`;
  if (sec < 3600) return `${Math.floor(sec / 60)}м`;
  return `${Math.floor(sec / 3600)}ч`;
}

export function SyncBadge({ status }: { status: SyncStatus }) {
  const map: Record<SyncStatus, string> = {
    synced: "bg-emerald-500/20 text-emerald-300",
    syncing: "bg-sky-500/20 text-sky-300",
    failed: "bg-rose-500/20 text-rose-300",
    pending: "bg-white/10 text-white/40",
    skipped: "bg-white/10 text-white/40",
  };
  return <span className={`px-2 py-0.5 rounded text-[11px] ${map[status]}`}>{status}</span>;
}

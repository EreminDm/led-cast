import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { fmtAge, fmtBytes, fmtDur } from "../format";
import type { CalDay, CalSlot, Player, PlayerCalendar, RuntimeView, SyncState, SyncStatus } from "../types";

export function Sync({ players }: { players: Player[] }) {
  const [states, setStates] = useState<Record<string, SyncState>>({});
  const [runtime, setRuntime] = useState<Record<string, RuntimeView>>({});
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  const [modal, setModal] = useState<string | null>(null); // playerId открытой модалки календаря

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
      <p className="mb-2 text-[11px] text-white/30">Клик по строке экрана — плейлист на неделю и статусы загрузки слотов.</p>
      <div className="overflow-x-auto rounded border border-white/10">
        <table className="w-full text-sm">
          <thead className="bg-white/5 text-white/50 text-xs">
            <tr>
              <th className="text-left px-3 py-2">Экран</th>
              <th className="text-left px-3 py-2">Режим</th>
              <th className="text-left px-3 py-2">Статус</th>
              <th className="text-left px-3 py-2">Играет</th>
              <th className="text-left px-3 py-2">Загрузка</th>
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
                <tr
                  key={p.id}
                  className="border-t border-white/5 cursor-pointer hover:bg-white/[0.03]"
                  onClick={() => setModal(p.id)}
                  title="Открыть план и статусы загрузки"
                >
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
                  <td className="px-3 py-2 text-right" onClick={(e) => e.stopPropagation()}>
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

      {modal && <PlayerCalendarModal playerId={modal} onClose={() => setModal(null)} />}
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

// MediaCell — байтовый прогресс загрузки медиа окна (spec_11): столбец «Загрузка».
function MediaCell({ rt }: { rt?: RuntimeView }) {
  if (!rt || rt.mediaTotal === 0) return <span className="text-white/30">—</span>;
  const pct = rt.downloadPercent ?? rt.mediaPercent;
  const full = rt.mediaReady >= rt.mediaTotal;
  return (
    <div className="min-w-[7rem]" title={`${fmtBytes(rt.mediaBytesReady)} из ${fmtBytes(rt.mediaBytesTotal)} · ${rt.mediaReady}/${rt.mediaTotal} файлов`}>
      <div className="flex items-center justify-between text-[11px]">
        <span className={full ? "text-emerald-300" : "text-amber-300"}>{Math.round(pct)}%</span>
        <span className="text-white/30">{rt.mediaReady}/{rt.mediaTotal}</span>
      </div>
      <div className="h-1 rounded bg-white/10 mt-1 overflow-hidden">
        <div className={`h-full ${full ? "bg-emerald-400" : "bg-amber-400"}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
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

// PlayerCalendarModal (spec_11 §6) — недельный план экрана + статусы загрузки слотов,
// собранные на hub (план hub + отчёт плеера). Зеркало вкладки «Расписание» плеера.
function PlayerCalendarModal({ playerId, onClose }: { playerId: string; onClose: () => void }) {
  const [cal, setCal] = useState<PlayerCalendar | null>(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    let stop = false;
    const tick = async () => {
      try {
        const c = await api.playerCalendar(playerId);
        if (!stop) {
          setCal(c);
          setErr("");
        }
      } catch (e) {
        if (!stop) setErr(String(e));
      }
    };
    void tick();
    const iv = setInterval(tick, 2500); // живой прогресс пока модалка открыта
    return () => {
      stop = true;
      clearInterval(iv);
    };
  }, [playerId]);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={onClose}>
      <div className="w-full max-w-5xl max-h-[88vh] overflow-y-auto rounded-lg border border-white/10 bg-neutral-900 p-5" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between mb-3">
          <h3 className="text-sm font-semibold">
            Загрузка экрана <span className="font-mono text-violet-300">{playerId}</span>
          </h3>
          <button className="btn-ghost" onClick={onClose}>
            ✕
          </button>
        </div>
        {err && <div className="mb-3 text-xs text-rose-400 break-all">{err}</div>}
        {!cal && !err && <div className="text-xs text-white/40">Загрузка…</div>}
        {cal && <CalHeader cal={cal} />}
        {cal && !cal.reported && (
          <p className="mb-3 text-xs text-amber-300/80">
            Плеер ещё не присылал отчётов — статусы слотов неизвестны (план показан из hub).
          </p>
        )}
        {cal && (
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            {cal.days.map((d) => (
              <CalDayCard key={d.date} day={d} />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

function CalHeader({ cal }: { cal: PlayerCalendar }) {
  const m = cal.media;
  const full = m.total > 0 && m.ready >= m.total;
  return (
    <div className="mb-3 flex flex-wrap items-center gap-3 text-xs">
      <span className={`px-2 py-0.5 rounded ${cal.online ? "bg-emerald-500/20 text-emerald-300" : "bg-rose-500/20 text-rose-300"}`}>
        {cal.online ? "online" : "offline"}
      </span>
      {cal.reported && <span className="text-white/40">репорт {fmtAge(cal.ageSec)} назад</span>}
      {cal.timezone && <span className="text-white/30">{cal.timezone}</span>}
      {cal.planStale && <span className="px-2 py-0.5 rounded bg-amber-500/20 text-amber-300">экран на старом плане</span>}
      {m.total > 0 && (
        <div className="flex items-center gap-2 ml-auto">
          <span className={full ? "text-emerald-300" : "text-amber-300"}>{m.ready}/{m.total} файлов</span>
          <div className="w-28 h-1.5 rounded bg-white/10 overflow-hidden">
            <div className={`h-full ${full ? "bg-emerald-400" : "bg-amber-400"}`} style={{ width: `${m.percent}%` }} />
          </div>
          <span className="text-white/50 tabular-nums">{Math.round(m.percent)}%</span>
          <span className="text-white/30">
            {fmtBytes(m.bytesReady)} / {fmtBytes(m.bytesTotal)}
          </span>
        </div>
      )}
    </div>
  );
}

const WEEKDAY = new Intl.DateTimeFormat("ru-RU", { weekday: "short" });
const DAYNUM = new Intl.DateTimeFormat("ru-RU", { day: "2-digit", month: "2-digit" });
const KIND_ICON: Record<string, string> = { video: "🎬", image: "🖼", widget: "🧩" };

function CalDayCard({ day }: { day: CalDay }) {
  const dt = new Date(day.date + "T00:00:00");
  const cap = day.capacity || day.filled;
  return (
    <div className={`rounded-lg border p-2.5 ${day.isToday ? "border-sky-400/50 bg-sky-500/5" : "border-white/10 bg-white/[0.03]"}`}>
      <div className="flex items-center justify-between mb-2">
        <div className="text-sm font-medium capitalize">
          {WEEKDAY.format(dt)} <span className="text-white/40">{DAYNUM.format(dt)}</span>
          {day.isToday && <span className="ml-1 text-[10px] text-sky-300">сегодня</span>}
        </div>
        <span className="text-[11px] text-white/50 tabular-nums">занято {day.filled}/{cap}</span>
      </div>
      <div className="space-y-1 max-h-72 overflow-y-auto pr-0.5">
        {day.slots.map((s) => (
          <CalSlotRow key={s.pos} slot={s} />
        ))}
      </div>
    </div>
  );
}

function CalSlotRow({ slot }: { slot: CalSlot }) {
  if (slot.state === "free")
    return (
      <div className="flex items-center gap-2 rounded border border-dashed border-white/10 px-2 py-1 text-[11px] text-white/25">
        <span className="w-5 tabular-nums text-white/20">{slot.pos}</span> свободно
      </div>
    );
  const c = slot.content;
  return (
    <div className="rounded border border-white/10 bg-white/[0.04] px-2 py-1">
      <div className="flex items-center gap-2 text-[11px]">
        <span className="w-5 tabular-nums text-white/40">{slot.pos}</span>
        <span>{KIND_ICON[c?.kind ?? ""] ?? "📄"}</span>
        <span className="flex-1 truncate" title={c?.name}>
          {c?.name || c?.assetSha?.slice(0, 8)}
        </span>
        <span className="text-white/30">{fmtDur(c?.durSec ?? 0)}</span>
      </div>
      <div className="flex items-center gap-2 mt-1">
        <CalSlotBadge slot={slot} />
        {c?.hasOverlay && <span className="text-[10px] text-violet-300/70">+оверлей</span>}
        {c?.partnerId && <span className="ml-auto text-[10px] text-white/30 truncate">{c.partnerId}</span>}
      </div>
    </div>
  );
}

function CalSlotBadge({ slot }: { slot: CalSlot }) {
  switch (slot.state) {
    case "ready":
      return <span className="text-[10px] text-emerald-300">готов</span>;
    case "verifying":
      return <span className="text-[10px] text-amber-300">обработка…</span>;
    case "pending":
      return <span className="text-[10px] text-white/40">в очереди</span>;
    case "failed":
      return <span className="text-[10px] text-rose-300">ошибка</span>;
    case "unknown":
      return <span className="text-[10px] text-white/30">нет данных</span>;
    case "downloading":
      return (
        <div className="flex items-center gap-1.5 flex-1">
          <div className="flex-1 h-1 rounded bg-white/10 overflow-hidden">
            <div className="h-full bg-amber-400 transition-all" style={{ width: `${slot.percent ?? 0}%` }} />
          </div>
          <span className="text-[10px] text-amber-300 tabular-nums">{Math.round(slot.percent ?? 0)}%</span>
        </div>
      );
    default:
      return null;
  }
}

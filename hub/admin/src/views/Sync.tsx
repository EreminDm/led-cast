import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { useCan } from "../role";
import { fmtAge, fmtBytes, fmtDur } from "../format";
import type { CalDay, CalSlot, Player, PlayerCalendar, RuntimeView, SyncState, SyncStatus } from "../types";

export function Sync({ players }: { players: Player[] }) {
  // Раздача — операционка (spec_18 §8): наблюдателю кнопок не показываем.
  const canOperate = useCan("operator");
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
      <div className="marker">
        Раздача и рантайм парка · {String(players.length).padStart(2, "0")}
        <span className="marker-ord">01</span>
        {canOperate && (
          <button className="btn-sky btn-lg marker-action" disabled={busy === "*"} onClick={syncAll}>
            {busy === "*" ? "Раздаю…" : "Раздать push-парк"}
          </button>
        )}
      </div>
      {err && <div className="alert mb-4">{err}</div>}
      <p className="lede mb-4">Клик по строке экрана — плейлист на неделю и статусы загрузки слотов.</p>
      <div className="table-box">
        <table className="data">
          <thead>
            <tr>
              <th>Экран</th>
              <th>Режим</th>
              <th>Статус</th>
              <th>Играет</th>
              <th>Загрузка</th>
              <th>Ревизия</th>
              <th>Обновлён</th>
              <th></th>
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
                  className="cursor-pointer"
                  onClick={() => setModal(p.id)}
                  title="Открыть план и статусы загрузки"
                >
                  <td>
                    <div className="cell-name">{p.name}</div>
                    <div className="cell-sub">{p.id}</div>
                  </td>
                  <td>
                    <span className="chip">{pull ? "pull" : "push"}</span>
                  </td>
                  <td>
                    {pull ? <OnlineBadge rt={rt} /> : <SyncBadge status={st?.status ?? "pending"} />}
                    {!pull && st?.reason && <div className="cell-sub max-w-xs break-words text-[var(--danger)]">{st.reason}</div>}
                  </td>
                  <td className="text-xs text-[var(--text-muted)]">
                    {pull ? <PlayingCell rt={rt} /> : <span>{st?.day || "—"} · {st?.items ?? 0} сл.</span>}
                  </td>
                  <td>{pull ? <MediaCell rt={rt} /> : <span className="text-[var(--text-soft)]">—</span>}</td>
                  <td className="font-mono text-[11px] text-[var(--text-muted)]">
                    {pull ? (rt?.appliedRevision ? rt.appliedRevision.slice(0, 8) : "—") : "—"}
                  </td>
                  <td className="font-mono text-[11px] text-[var(--text-soft)]">
                    {pull ? (rt ? `${fmtAge(rt.ageSec)} назад` : "нет репортов") : st?.updatedAt ? new Date(st.updatedAt).toLocaleString() : "—"}
                  </td>
                  <td className="text-right" onClick={(e) => e.stopPropagation()}>
                    {pull ? (
                      <span className="text-[11px] text-[var(--text-soft)]">сам тянет</span>
                    ) : (
                      canOperate && (
                        <button className="btn-ghost" disabled={busy === p.id} onClick={() => syncOne(p.id)}>
                          {busy === p.id ? "…" : "Раздать"}
                        </button>
                      )
                    )}
                  </td>
                </tr>
              );
            })}
            {players.length === 0 && (
              <tr>
                <td colSpan={8} className="px-3 py-6 text-center text-[var(--text-soft)]">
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
  // Нет репортов — это «не знаем», а не «офлайн»: полый маркер и слово.
  if (!rt) return <span className="status status-unknown">неизвестен</span>;
  // Погасший экран серым, не красным: состояние, а не поломка (DEBTS 4).
  return (
    <span className={`status ${rt.online ? "status-online" : "status-offline"}`}>
      {rt.online ? "online" : "offline"}
    </span>
  );
}

function PlayingCell({ rt }: { rt?: RuntimeView }) {
  if (!rt || !rt.playingDate) return <span className="text-[var(--text-soft)]">—</span>;
  return (
    <div>
      <div className="flex items-center gap-1.5">
        <span className={`inline-block h-2 w-2 ${rt.playingActive ? "bg-[var(--success)]" : "bg-[var(--offline)]"}`} />
        <span className="text-[var(--text)]">{rt.playingDate}</span>
      </div>
      <div className="text-[11px] text-[var(--text-soft)]">
        {rt.playingPlaylist || "—"} · {rt.playingItems} сл.{rt.playingActive ? "" : " (не играет)"}
      </div>
    </div>
  );
}

// MediaCell — байтовый прогресс загрузки медиа окна (spec_11): столбец «Загрузка».
function MediaCell({ rt }: { rt?: RuntimeView }) {
  if (!rt || rt.mediaTotal === 0) return <span className="text-[var(--text-soft)]">—</span>;
  const pct = rt.downloadPercent ?? rt.mediaPercent;
  const full = rt.mediaReady >= rt.mediaTotal;
  return (
    <div className="min-w-[7rem]" title={`${fmtBytes(rt.mediaBytesReady)} из ${fmtBytes(rt.mediaBytesTotal)} · ${rt.mediaReady}/${rt.mediaTotal} файлов`}>
      <div className="flex items-center justify-between text-[11px]">
        <span className={full ? "text-[var(--success)]" : "text-[var(--warning)]"}>{Math.round(pct)}%</span>
        <span className="text-[var(--text-soft)]">{rt.mediaReady}/{rt.mediaTotal}</span>
      </div>
      <div className="h-1 rounded bg-[var(--surface-soft)] mt-1 overflow-hidden">
        <div className={`h-full ${full ? "bg-[var(--success)]" : "bg-[var(--warning)]"}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export function SyncBadge({ status }: { status: SyncStatus }) {
  // Янтарь для `syncing`, не голубой: зелёный означал бы «готово», а красный
  // тратил бы тревогу на каждую строку идущей раздачи (DEBTS 4).
  const map: Record<SyncStatus, string> = {
    synced: "status-online",
    syncing: "status-progress",
    failed: "status-failed",
    pending: "status-unknown",
    skipped: "status-unknown",
  };
  return <span className={`status ${map[status]}`}>{status}</span>;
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
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-[rgba(0,0,0,0.6)] p-4" onClick={onClose}>
      <div className="w-full max-w-5xl max-h-[88vh] overflow-y-auto rounded-lg border border-[var(--line)] bg-[var(--surface)] p-5" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between mb-3">
          <h3 className="text-sm font-semibold">
            Загрузка экрана <span className="font-mono text-[var(--text-muted)]">{playerId}</span>
          </h3>
          <button className="btn-ghost" onClick={onClose}>
            ×
          </button>
        </div>
        {err && <div className="mb-3 text-xs text-[var(--danger)] break-all">{err}</div>}
        {!cal && !err && <div className="text-xs text-[var(--text-soft)]">Загрузка…</div>}
        {cal && <CalHeader cal={cal} />}
        {cal && !cal.reported && (
          <p className="mb-3 text-xs text-[var(--warning)]">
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
      <span className={`px-2 py-0.5 rounded ${cal.online ? "bg-[var(--success-soft)] text-[var(--success)]" : "bg-[var(--danger-soft)] text-[var(--danger)]"}`}>
        {cal.online ? "online" : "offline"}
      </span>
      {cal.reported && <span className="text-[var(--text-soft)]">репорт {fmtAge(cal.ageSec)} назад</span>}
      {cal.timezone && <span className="text-[var(--text-soft)]">{cal.timezone}</span>}
      {cal.planStale && <span className="px-2 py-0.5 rounded bg-[var(--warning-soft)] text-[var(--warning)]">экран на старом плане</span>}
      {m.total > 0 && (
        <div className="flex items-center gap-2 ml-auto">
          <span className={full ? "text-[var(--success)]" : "text-[var(--warning)]"}>{m.ready}/{m.total} файлов</span>
          <div className="w-28 h-1.5 rounded bg-[var(--surface-soft)] overflow-hidden">
            <div className={`h-full ${full ? "bg-[var(--success)]" : "bg-[var(--warning)]"}`} style={{ width: `${m.percent}%` }} />
          </div>
          <span className="text-[var(--text-muted)] tabular-nums">{Math.round(m.percent)}%</span>
          <span className="text-[var(--text-soft)]">
            {fmtBytes(m.bytesReady)} / {fmtBytes(m.bytesTotal)}
          </span>
        </div>
      )}
    </div>
  );
}

const WEEKDAY = new Intl.DateTimeFormat("ru-RU", { weekday: "short" });
const DAYNUM = new Intl.DateTimeFormat("ru-RU", { day: "2-digit", month: "2-digit" });
// Метки типа вместо эмодзи: эмодзи рисуются системным шрифтом и рвут моно-сетку
// (DEBTS 4). Три буквы читаются и печатаются одинаково везде.
const KIND_ICON: Record<string, string> = { video: "VID", image: "IMG", widget: "WGT" };

function CalDayCard({ day }: { day: CalDay }) {
  const dt = new Date(day.date + "T00:00:00");
  const cap = day.capacity || day.filled;
  return (
    <div className={`rounded-lg border p-2.5 ${day.isToday ? "border-[var(--primary-border)] bg-[var(--primary-soft)]" : "border-[var(--line)] bg-[var(--row-hover)]"}`}>
      <div className="flex items-center justify-between mb-2">
        <div className="text-sm font-medium capitalize">
          {WEEKDAY.format(dt)} <span className="text-[var(--text-soft)]">{DAYNUM.format(dt)}</span>
          {day.isToday && <span className="ml-1 text-[10px] text-[var(--primary)]">сегодня</span>}
        </div>
        <span className="text-[11px] text-[var(--text-muted)] tabular-nums">занято {day.filled}/{cap}</span>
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
      <div className="flex items-center gap-2 rounded border border-dashed border-[var(--line)] px-2 py-1 text-[11px] text-[var(--text-soft)]">
        <span className="w-5 tabular-nums text-[var(--text-soft)]">{slot.pos}</span> свободно
      </div>
    );
  const c = slot.content;
  return (
    <div className="rounded border border-[var(--line)] bg-white/[0.04] px-2 py-1">
      <div className="flex items-center gap-2 text-[11px]">
        <span className="w-5 tabular-nums text-[var(--text-soft)]">{slot.pos}</span>
        <span>{KIND_ICON[c?.kind ?? ""] ?? "📄"}</span>
        <span className="flex-1 truncate" title={c?.name}>
          {c?.name || c?.assetSha?.slice(0, 8)}
        </span>
        <span className="text-[var(--text-soft)]">{fmtDur(c?.durSec ?? 0)}</span>
      </div>
      <div className="flex items-center gap-2 mt-1">
        <CalSlotBadge slot={slot} />
        {c?.hasOverlay && <span className="text-[10px] text-[var(--text-muted)]/70">+оверлей</span>}
        {c?.partnerId && <span className="ml-auto text-[10px] text-[var(--text-soft)] truncate">{c.partnerId}</span>}
      </div>
    </div>
  );
}

function CalSlotBadge({ slot }: { slot: CalSlot }) {
  switch (slot.state) {
    case "ready":
      return <span className="text-[10px] text-[var(--success)]">готов</span>;
    case "verifying":
      return <span className="text-[10px] text-[var(--warning)]">обработка…</span>;
    case "pending":
      return <span className="text-[10px] text-[var(--text-soft)]">в очереди</span>;
    case "failed":
      return <span className="text-[10px] text-[var(--danger)]">ошибка</span>;
    case "unknown":
      return <span className="text-[10px] text-[var(--text-soft)]">нет данных</span>;
    case "downloading":
      return (
        <div className="flex items-center gap-1.5 flex-1">
          <div className="flex-1 h-1 rounded bg-[var(--surface-soft)] overflow-hidden">
            <div className="h-full bg-[var(--warning)] transition-all" style={{ width: `${slot.percent ?? 0}%` }} />
          </div>
          <span className="text-[10px] text-[var(--warning)] tabular-nums">{Math.round(slot.percent ?? 0)}%</span>
        </div>
      );
    default:
      return null;
  }
}

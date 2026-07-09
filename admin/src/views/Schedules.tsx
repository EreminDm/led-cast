import { useState } from "react";
import type { ReactNode } from "react";
import { api } from "../api";
import { fmtBytes, fmtDur } from "../format";
import type { PlanWeek, PlanWeekDay, PlanWeekMedia, PlanWeekSlot, Schedule } from "../types";

const DAYS = [
  { n: 1, l: "Пн" },
  { n: 2, l: "Вт" },
  { n: 3, l: "Ср" },
  { n: 4, l: "Чт" },
  { n: 5, l: "Пт" },
  { n: 6, l: "Сб" },
  { n: 0, l: "Вс" },
];

const WEEKDAY = new Intl.DateTimeFormat("ru-RU", { weekday: "short" });
const DAYNUM = new Intl.DateTimeFormat("ru-RU", { day: "2-digit", month: "2-digit" });
const parseDate = (d: string) => new Date(d + "T00:00:00");
const KIND_ICON: Record<string, string> = { video: "🎬", image: "🖼", widget: "🧩" };

// Вкладка «Расписание» (spec_10): первичный блок — недельный план от hub с прогрессом
// загрузки слотов; вторичный (свёрнутый) — локальный дейпартинг композиций (spec_1).
export function Schedules({
  planWeek,
  schedules,
  onChange,
}: {
  planWeek: PlanWeek | null;
  schedules: Schedule[];
  onChange: () => void;
}) {
  return (
    <div className="space-y-6">
      <WeekPlan planWeek={planWeek} />
      <LocalSchedules schedules={schedules} onChange={onChange} />
    </div>
  );
}

function WeekPlan({ planWeek }: { planWeek: PlanWeek | null }) {
  if (!planWeek) return <p className="text-white/40 text-sm">Загрузка недельного плана…</p>;
  if (!planWeek.available)
    return (
      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <h2 className="text-sm font-semibold text-white/80 mb-1">Недельный план</h2>
        <p className="text-white/40 text-sm">
          Плеер не в pull-режиме (нет hub) — недельного плана и докачки медиа нет.
        </p>
      </section>
    );
  return (
    <section>
      <div className="flex items-center justify-between mb-3 flex-wrap gap-2">
        <h2 className="text-sm font-semibold text-white/70">
          Недельный план — загрузка медиа
          {planWeek.timezone && <span className="text-white/30 font-normal"> · {planWeek.timezone}</span>}
        </h2>
        <div className="flex items-center gap-3 flex-wrap">
          <MediaSummary m={planWeek.media} />
          {planWeek.diskFreeBytes ? (
            <span className="text-white/30 text-xs">свободно {fmtBytes(planWeek.diskFreeBytes)}</span>
          ) : null}
          <SyncNowButton />
        </div>
      </div>
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {planWeek.days.map((d) => (
          <DayCard key={d.date} day={d} />
        ))}
      </div>
    </section>
  );
}

// SyncNowButton — «синхронизировать сейчас» (spec_10 §9-I5): форсирует докачку.
function SyncNowButton() {
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  return (
    <button
      className="btn-ghost text-xs whitespace-nowrap"
      disabled={busy}
      title="Форсировать докачку недостающего медиа сейчас"
      onClick={async () => {
        setBusy(true);
        try {
          await api.syncNow();
          setDone(true);
          setTimeout(() => setDone(false), 2000);
        } catch {
          /* игнор — результат виден в следующем поллинге */
        }
        setBusy(false);
      }}
    >
      {busy ? "…" : done ? "запущено ✓" : "↻ синхронизировать"}
    </button>
  );
}

function MediaSummary({ m }: { m: PlanWeekMedia }) {
  if (m.total === 0) return <span className="text-white/40 text-xs">нет медиа в плане</span>;
  const full = m.ready >= m.total;
  return (
    <div className="flex items-center gap-2 text-xs">
      <span className={full ? "text-emerald-300" : "text-amber-300"}>
        {m.ready}/{m.total} файлов
      </span>
      <div className="w-28 h-1.5 rounded bg-white/10 overflow-hidden">
        <div className={`h-full ${full ? "bg-emerald-400" : "bg-amber-400"}`} style={{ width: `${m.percent}%` }} />
      </div>
      <span className="text-white/50 tabular-nums">{Math.round(m.percent)}%</span>
      <span className="text-white/30">
        {fmtBytes(m.bytesReady)} / {fmtBytes(m.bytesTotal)}
      </span>
    </div>
  );
}

function DayCard({ day }: { day: PlanWeekDay }) {
  const dt = parseDate(day.date);
  const cap = day.capacity || day.filled;
  return (
    <div
      className={`rounded-lg border p-2.5 ${
        day.isToday ? "border-sky-400/50 bg-sky-500/5" : "border-white/10 bg-white/[0.03]"
      }`}
    >
      <div className="flex items-start justify-between mb-2">
        <div>
          <div className="text-sm font-medium capitalize">
            {WEEKDAY.format(dt)} <span className="text-white/40">{DAYNUM.format(dt)}</span>
          </div>
          <div className="flex gap-1 mt-0.5">
            {day.isToday && <Badge className="bg-sky-500/20 text-sky-300">сегодня</Badge>}
            {day.onAir && <Badge className="bg-emerald-500/20 text-emerald-300">в эфире</Badge>}
          </div>
        </div>
        <div className="text-right">
          <div className="text-[11px] text-white/50 tabular-nums">
            занято {day.filled}/{cap}
          </div>
          {day.filled > 0 && (
            <div className={`text-[11px] ${day.dayReady ? "text-emerald-300" : "text-amber-300"}`}>
              {day.dayReady ? "готов ✓" : "готовим…"}
            </div>
          )}
        </div>
      </div>
      <div className="space-y-1 max-h-72 overflow-y-auto pr-0.5">
        {day.slots.map((s) => (
          <SlotRow key={s.pos} slot={s} />
        ))}
        {day.slots.length === 0 && (
          <p className="text-[11px] text-white/30 py-2 text-center">эфир не запланирован</p>
        )}
      </div>
    </div>
  );
}

function SlotRow({ slot }: { slot: PlanWeekSlot }) {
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
        <SlotBadge slot={slot} />
        {c?.overlay && c.overlay.state !== "ready" && (
          <span className="text-[10px] text-violet-300/70" title={`оверлей: ${c.overlay.name}`}>
            +оверлей
          </span>
        )}
        {c?.partnerId && <span className="ml-auto text-[10px] text-white/30 truncate">{c.partnerId}</span>}
      </div>
    </div>
  );
}

function SlotBadge({ slot }: { slot: PlanWeekSlot }) {
  switch (slot.state) {
    case "ready":
      return <span className="text-[10px] text-emerald-300">готов</span>;
    case "verifying":
      return <span className="text-[10px] text-amber-300">обработка…</span>;
    case "pending":
      return <span className="text-[10px] text-white/40">в очереди</span>;
    case "failed":
      return <span className="text-[10px] text-rose-300">ошибка</span>;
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

function Badge({ children, className }: { children: ReactNode; className: string }) {
  return <span className={`px-1.5 py-0.5 rounded text-[10px] ${className}`}>{children}</span>;
}

// LocalSchedules — прежний дейпартинг композиций (spec_1); вторичный свёрнутый блок,
// т.к. это иная сущность, чем недельный рекламный план от hub.
const blank = (): Schedule => ({
  id: "",
  compositionId: "",
  window: { days: [], start: "00:00", end: "23:59" },
  priority: 0,
});

function LocalSchedules({ schedules, onChange }: { schedules: Schedule[]; onChange: () => void }) {
  const [draft, setDraft] = useState<Schedule>(blank());
  const [err, setErr] = useState("");

  function toggleDay(n: number) {
    setDraft((d) => {
      const has = d.window.days.includes(n);
      return { ...d, window: { ...d.window, days: has ? d.window.days.filter((x) => x !== n) : [...d.window.days, n] } };
    });
  }
  async function save() {
    if (!draft.id.trim() || !draft.compositionId.trim()) {
      setErr("нужны id и compositionId");
      return;
    }
    try {
      await api.saveSchedule(draft);
      setDraft(blank());
      setErr("");
      onChange();
    } catch (e) {
      setErr(String(e));
    }
  }

  return (
    <details className="rounded-xl border border-white/10 bg-white/[0.03]">
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold text-white/70">
        Локальные расписания композиций (дейпартинг) — {schedules.length}
      </summary>
      <div className="grid gap-5 lg:grid-cols-2 p-4 pt-0">
        <section>
          <p className="text-white/40 text-xs mb-3">
            Активное окно с наибольшим priority задаёт композицию; пусто — базовая. Тейковер — поверх.
          </p>
          <div className="space-y-2">
            {schedules.map((s) => (
              <div key={s.id} className="flex items-center gap-3 text-sm bg-white/5 rounded p-2">
                <div className="flex-1">
                  <div className="font-medium">
                    {s.id} → <span className="text-sky-300">{s.compositionId}</span>
                  </div>
                  <div className="text-white/50 text-xs">
                    {s.window.days.length ? s.window.days.map((d) => DAYS.find((x) => x.n === d)?.l).join(",") : "каждый день"}{" "}
                    · {s.window.start}–{s.window.end} · prio {s.priority}
                  </div>
                </div>
                <button className="btn-ghost hover:bg-red-900/40" onClick={async () => (await api.deleteSchedule(s.id), onChange())}>
                  удалить
                </button>
              </div>
            ))}
            {schedules.length === 0 && <p className="text-white/40 text-sm">нет расписаний</p>}
          </div>
        </section>

        <section>
          <h3 className="text-sm font-semibold text-white/80 mb-3">Новое расписание</h3>
          <div className="space-y-3 text-sm">
            <div className="flex gap-3">
              <input className="input flex-1" placeholder="id" value={draft.id} onChange={(e) => setDraft({ ...draft, id: e.target.value })} />
              <input
                className="input flex-1"
                placeholder="compositionId (default / promo)"
                list="comps"
                value={draft.compositionId}
                onChange={(e) => setDraft({ ...draft, compositionId: e.target.value })}
              />
              <datalist id="comps">
                <option value="default" />
                <option value="promo" />
              </datalist>
            </div>
            <div className="flex flex-wrap gap-1">
              {DAYS.map((d) => (
                <button
                  key={d.n}
                  onClick={() => toggleDay(d.n)}
                  className={`px-2.5 py-1 rounded text-xs ${draft.window.days.includes(d.n) ? "bg-sky-600" : "bg-white/10"}`}
                >
                  {d.l}
                </button>
              ))}
              <span className="text-white/40 text-xs self-center ml-2">пусто = каждый день</span>
            </div>
            <div className="flex items-center gap-3">
              <label className="text-white/60">с</label>
              <input type="time" className="input" value={draft.window.start} onChange={(e) => setDraft({ ...draft, window: { ...draft.window, start: e.target.value } })} />
              <label className="text-white/60">до</label>
              <input type="time" className="input" value={draft.window.end} onChange={(e) => setDraft({ ...draft, window: { ...draft.window, end: e.target.value } })} />
              <label className="text-white/60 ml-2">priority</label>
              <input type="number" className="input w-20" value={draft.priority} onChange={(e) => setDraft({ ...draft, priority: Number(e.target.value) })} />
            </div>
            <button className="btn-sky" onClick={save}>
              Добавить
            </button>
            {err && <p className="text-red-300 text-xs">{err}</p>}
          </div>
        </section>
      </div>
    </details>
  );
}

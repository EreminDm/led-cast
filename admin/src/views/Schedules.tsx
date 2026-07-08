import { useState } from "react";
import { api } from "../api";
import type { Schedule } from "../types";

const DAYS = [
  { n: 1, l: "Пн" },
  { n: 2, l: "Вт" },
  { n: 3, l: "Ср" },
  { n: 4, l: "Чт" },
  { n: 5, l: "Пт" },
  { n: 6, l: "Сб" },
  { n: 0, l: "Вс" },
];

const blank = (): Schedule => ({ id: "", compositionId: "", window: { days: [], start: "00:00", end: "23:59" }, priority: 0 });

export function Schedules({ schedules, onChange }: { schedules: Schedule[]; onChange: () => void }) {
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
    <div className="grid gap-5 lg:grid-cols-2">
      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <h2 className="text-sm font-semibold text-white/80 mb-3">Расписания ({schedules.length})</h2>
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
                  {s.window.days.length ? s.window.days.map((d) => DAYS.find((x) => x.n === d)?.l).join(",") : "каждый день"} ·{" "}
                  {s.window.start}–{s.window.end} · prio {s.priority}
                </div>
              </div>
              <button
                className="btn-ghost hover:bg-red-900/40"
                onClick={async () => (await api.deleteSchedule(s.id), onChange())}
              >
                удалить
              </button>
            </div>
          ))}
          {schedules.length === 0 && <p className="text-white/40 text-sm">нет расписаний</p>}
        </div>
      </section>

      <section className="rounded-xl border border-white/10 bg-white/[0.03] p-4">
        <h2 className="text-sm font-semibold text-white/80 mb-3">Новое расписание</h2>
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
  );
}

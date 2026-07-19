import { useEffect, useRef, useState } from "react";
import { api, parseApiError } from "../api";
import type { WidgetTypeInfo } from "../types";

// Раздел «Виджеты» (spec_14 §9, spec_15 §8) — каталог типов виджетов из реестра
// хаба (GET /api/widgets). Слева карточки типов, справа описание выбранного: как
// работает и как подключить к кампании. Реализованные типы: time_of_day (spec_15);
// temperature (spec_14) появится, когда попадёт в реестр бэка.
export function Widgets() {
  const [items, setItems] = useState<WidgetTypeInfo[]>([]);
  const [sel, setSel] = useState<string>("");
  const [err, setErr] = useState("");

  useEffect(() => {
    void (async () => {
      try {
        const ws = await api.widgets();
        setItems(ws);
        setSel((cur) => cur || ws[0]?.type || "");
      } catch (e) {
        setErr(parseApiError(e).message);
      }
    })();
  }, []);

  const current = items.find((w) => w.type === sel) ?? null;

  return (
    <div className="max-w-5xl">
      <div className="mb-4">
        <h2 className="text-lg font-semibold">Виджеты</h2>
        <p className="text-sm text-white/50">
          Умный базовый ролик, который сам подстраивается под контекст. Виджет вешается на строку
          версии базового ролика в форме кампании и выбирает конкретный ролик по сигналу.
        </p>
      </div>

      {err && <div className="mb-3 rounded bg-red-500/15 px-3 py-2 text-sm text-red-300">{err}</div>}

      <div className="grid grid-cols-1 gap-4 md:grid-cols-[18rem_1fr]">
        <div className="flex flex-col gap-2">
          {items.map((w) => (
            <button
              key={w.type}
              onClick={() => setSel(w.type)}
              className={`rounded border px-3 py-3 text-left transition ${
                sel === w.type ? "border-sky-500 bg-sky-500/10" : "border-white/10 bg-white/5 hover:bg-white/10"
              }`}
            >
              <div className="font-medium">{w.title}</div>
              <div className="mt-1 text-xs text-white/50">{w.summary}</div>
            </button>
          ))}
          {!items.length && !err && <div className="text-sm text-white/40">Загрузка…</div>}
        </div>

        {current && (
          <div className="rounded border border-white/10 bg-white/5 p-4">
            <div className="flex items-baseline justify-between gap-3">
              <h3 className="text-base font-semibold">{current.title}</h3>
              <code className="text-xs text-white/40">{current.type}</code>
            </div>
            <p className="mt-2 text-sm text-white/70">{current.summary}</p>

            {/* Живой сигнал выбранного виджета: температурный — текущая t°, временной —
                текущее время (в TZ парка). Помогает подобрать пороги/окна на глаз. */}
            {current.type === "temperature" && <TempNow />}
            {current.type === "time_of_day" && <TimeNow />}

            <h4 className="mt-4 text-xs font-semibold uppercase tracking-wide text-white/40">Как подключить</h4>
            <p className="mt-1 whitespace-pre-line text-sm text-white/70">{current.howTo}</p>

            {current.maxN > 0 && (
              <p className="mt-3 text-xs text-white/40">Максимум слотов/порогов: {current.maxN}</p>
            )}

            <h4 className="mt-4 text-xs font-semibold uppercase tracking-wide text-white/40">Важно</h4>
            <ul className="mt-1 list-disc pl-5 text-sm text-white/60">
              <li>Виджет занимает тот же один слот — число рекламных позиций не меняется.</li>
              <li>Вне сигнала/при неопределённости играет базовый ролик версии (фолбэк всегда определён).</li>
              <li>Виджет вешается на каждую версию отдельно и композитится с ротацией по циклам.</li>
            </ul>
          </div>
        )}
      </div>
    </div>
  );
}

// TempNow — живой предпросмотр температурного сигнала (spec_14): текущая t° города
// у weather-сервиса. Город задаётся вводом (по умолчанию Алматы), обновление раз в
// 5 мин (t° меняется медленно). weather не подключён → мягкая подсказка.
function TempNow() {
  const [city, setCity] = useState("Алматы");
  const [q, setQ] = useState("Алматы");
  const [data, setData] = useState<{ tempC: number; observedAt: string; stale: boolean } | null>(null);
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    const key = q.trim();
    if (!key) {
      setData(null);
      setErr("");
      return;
    }
    let alive = true;
    const load = async () => {
      setLoading(true);
      try {
        const r = await api.weather(key);
        if (!alive) return;
        setData({ tempC: r.tempC, observedAt: r.observedAt, stale: r.stale });
        setErr("");
      } catch (e) {
        if (!alive) return;
        setData(null);
        setErr(parseApiError(e).message);
      } finally {
        if (alive) setLoading(false);
      }
    };
    void load();
    const id = setInterval(load, 5 * 60 * 1000);
    return () => {
      alive = false;
      clearInterval(id);
    };
  }, [q]);

  return (
    <div className="mt-3 rounded border border-white/10 bg-white/5 p-3">
      <div className="flex items-center justify-between gap-3">
        <div className="text-xs uppercase tracking-wide text-white/40">Сейчас</div>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setQ(city);
          }}
          className="flex items-center gap-1"
        >
          <input
            value={city}
            onChange={(e) => setCity(e.target.value)}
            placeholder="город"
            className="w-32 rounded border border-white/10 bg-black/20 px-2 py-1 text-xs outline-none focus:border-sky-500"
          />
          <button type="submit" className="rounded border border-white/10 px-2 py-1 text-xs hover:bg-white/10">
            обновить
          </button>
        </form>
      </div>
      {data ? (
        <div className="mt-2 flex items-baseline gap-2">
          <span className="text-3xl font-semibold tabular-nums">{Math.round(data.tempC)}°</span>
          <span className="text-sm text-white/50">{q.trim()}</span>
          {data.stale && (
            <span className="rounded bg-amber-500/20 px-1.5 py-0.5 text-[11px] text-amber-300">устаревшая</span>
          )}
        </div>
      ) : err ? (
        <div className="mt-2 text-xs text-amber-300/80">
          {/eather service not configured/i.test(err) ? "weather-сервис не подключён (--weather-url)" : err}
        </div>
      ) : (
        <div className="mt-2 text-xs text-white/40">{loading ? "загрузка…" : "—"}</div>
      )}
    </div>
  );
}

// TimeNow — живой предпросмотр временного сигнала (spec_15): текущее время в TZ
// парка (из GET /api/time). Тикает локально, синхронизируясь со временем хаба —
// именно в этой шкале плеер оценивает окна виджета.
function TimeNow() {
  const [tz, setTz] = useState("");
  const [now, setNow] = useState<Date>(() => new Date());
  const skewRef = useRef(0); // serverUnixMs − clientNow в момент синка

  useEffect(() => {
    let alive = true;
    api
      .time()
      .then((t) => {
        if (!alive) return;
        setTz(t.tz);
        skewRef.current = t.unixMs - Date.now();
      })
      .catch(() => {});
    const id = setInterval(() => setNow(new Date(Date.now() + skewRef.current)), 1000);
    return () => {
      alive = false;
      clearInterval(id);
    };
  }, []);

  const fmt = new Intl.DateTimeFormat("ru-RU", {
    ...(tz ? { timeZone: tz } : {}),
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });

  return (
    <div className="mt-3 rounded border border-white/10 bg-white/5 p-3">
      <div className="text-xs uppercase tracking-wide text-white/40">Сейчас</div>
      <div className="mt-2 flex items-baseline gap-2">
        <span className="text-3xl font-semibold tabular-nums">{fmt.format(now)}</span>
        <span className="text-sm text-white/50">{tz || "локальное время"}</span>
      </div>
    </div>
  );
}

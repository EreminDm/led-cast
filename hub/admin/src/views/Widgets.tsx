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
      {/* Заголовка раздела здесь нет: его печатает шапка рабочей области (T16.5). */}
      <p className="lede mb-6">
        Умный базовый ролик, который сам подстраивается под контекст. Виджет вешается на строку
        версии базового ролика в форме кампании и выбирает конкретный ролик по сигналу.
      </p>

      <div className="marker">
        Типы виджетов<span className="marker-ord">01</span>
      </div>

      {err && <div className="alert mb-4">{err}</div>}

      <div className="grid grid-cols-1 gap-6 md:grid-cols-[18rem_1fr]">
        <div className="flex flex-col gap-0.5">
          {items.map((w) => (
            <button
              key={w.type}
              onClick={() => setSel(w.type)}
              className={`card-pick${sel === w.type ? " is-on" : ""}`}
            >
              <div className="card-pick-title">{w.title}</div>
              <div className="card-pick-sub">{w.summary}</div>
            </button>
          ))}
          {!items.length && !err && <div className="text-[13px] text-[var(--text-soft)]">Загрузка…</div>}
        </div>

        {current && (
          <div className="panel border-[var(--line-strong)] px-[22px] pb-[22px] pt-5">
            <div className="flex items-baseline justify-between gap-3">
              <h3 className="text-[17px] font-bold">{current.title}</h3>
              <code className="font-mono text-[11px] text-[var(--text-soft)]">{current.type}</code>
            </div>
            <p className="mt-2 text-[13px] text-[var(--text-muted)]">{current.summary}</p>

            {/* Живой сигнал выбранного виджета: температурный — текущая t°, временной —
                текущее время (в TZ парка). Помогает подобрать пороги/окна на глаз. */}
            {current.type === "temperature" && <TempNow />}
            {current.type === "time_of_day" && <TimeNow />}

            <h4 className="marker mt-6">Как подключить</h4>
            <p className="mt-1 whitespace-pre-line text-[13px] leading-relaxed text-[var(--text-muted)]">{current.howTo}</p>

            {current.maxN > 0 && (
              <p className="hint">Максимум слотов/порогов: {current.maxN}</p>
            )}

            <h4 className="marker mt-6">Важно</h4>
            <ul className="mt-1 list-disc pl-5 text-[13px] leading-relaxed text-[var(--text-muted)]">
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
    <div className="panel mt-4">
      <div className="flex items-center justify-between gap-3">
        <div className="label mb-0">Сейчас</div>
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
            className="input h-[26px] w-32 text-xs"
          />
          <button type="submit" className="btn-ghost">
            обновить
          </button>
        </form>
      </div>
      {data ? (
        <div className="mt-2 flex items-baseline gap-3">
          <span className="metric">{Math.round(data.tempC)}°</span>
          <span className="text-[13px] text-[var(--text-muted)]">{q.trim()}</span>
          {data.stale && (
            <span className="chip border-[var(--warning-border)] text-[var(--warning)]">устаревшая</span>
          )}
        </div>
      ) : err ? (
        <div className="hint text-[var(--warning)]">
          {/eather service not configured/i.test(err) ? "weather-сервис не подключён (--weather-url)" : err}
        </div>
      ) : (
        <div className="hint">{loading ? "загрузка…" : "—"}</div>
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
    <div className="panel mt-4">
      <div className="label">Сейчас</div>
      <div className="flex items-baseline gap-3">
        <span className="metric">{fmt.format(now)}</span>
        <span className="text-[13px] text-[var(--text-muted)]">{tz || "локальное время"}</span>
      </div>
    </div>
  );
}

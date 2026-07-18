import { useEffect, useState } from "react";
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

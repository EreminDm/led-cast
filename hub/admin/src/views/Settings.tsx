import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import type { HubTime } from "../types";

// Частые IANA-таймзоны для быстрого выбора (список — подсказка, ввод свободный).
const COMMON_TZ = [
  "Asia/Almaty",
  "Asia/Aqtobe",
  "Asia/Tashkent",
  "Asia/Bishkek",
  "Europe/Moscow",
  "Europe/Amsterdam",
  "Europe/London",
  "UTC",
];

// Settings — раздел настроек hub (spec_7.1 §6): таймзона парка, ручная коррекция
// часов и живые часы hub (поллинг /api/time).
export function Settings() {
  const [tz, setTz] = useState("");
  const [offsetSec, setOffsetSec] = useState(0);
  const [publicBaseUrl, setPublicBaseUrl] = useState("");
  const [planHorizonDays, setPlanHorizonDays] = useState(8);
  const [time, setTime] = useState<HubTime | null>(null);
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState("");
  const [ok, setOk] = useState(false);

  const loadSettings = useCallback(async () => {
    try {
      const s = await api.settings();
      setTz(s.tz);
      setOffsetSec(s.clockOffsetSec);
      setPublicBaseUrl(s.publicBaseUrl);
      setPlanHorizonDays(s.planHorizonDays);
    } catch (e) {
      setErr(String(e));
    }
  }, []);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  // Живые часы hub: тикаем раз в секунду по /api/time.
  useEffect(() => {
    let alive = true;
    const tick = async () => {
      try {
        const t = await api.time();
        if (alive) setTime(t);
      } catch {
        /* показывается ниже как «—» */
      }
    };
    void tick();
    const h = setInterval(tick, 1000);
    return () => {
      alive = false;
      clearInterval(h);
    };
  }, []);

  async function save() {
    setSaving(true);
    setErr("");
    setOk(false);
    try {
      const saved = await api.saveSettings({
        tz,
        clockOffsetSec: offsetSec,
        publicBaseUrl,
        planHorizonDays,
      });
      setTz(saved.tz);
      setOffsetSec(saved.clockOffsetSec);
      setPublicBaseUrl(saved.publicBaseUrl);
      setPlanHorizonDays(saved.planHorizonDays);
      setOk(true);
      setTimeout(() => setOk(false), 2000);
    } catch (e) {
      setErr(String(e));
    }
    setSaving(false);
  }

  // Пин на абсолютное HH:MM: offset = желаемое − системное «сейчас».
  function pinToLocalTime(hhmm: string) {
    if (!time || !hhmm) return;
    const [h, m] = hhmm.split(":").map(Number);
    if (Number.isNaN(h) || Number.isNaN(m)) return;
    // Системное «сейчас» = now − текущий offset (в мс).
    const sysNow = time.unixMs - time.offsetSec * 1000;
    const hubNow = new Date(time.now);
    const target = new Date(hubNow);
    target.setHours(h, m, Math.floor((sysNow / 1000) % 60), 0);
    setOffsetSec(Math.round((target.getTime() - sysNow) / 1000));
  }

  return (
    <section className="max-w-2xl">
      <h2 className="text-sm font-semibold text-white/70 mb-3">Настройки времени (spec_7.1)</h2>

      {/* Живые часы hub */}
      <div className="rounded border border-white/10 bg-white/5 p-4 mb-4">
        <div className="text-xs text-white/40 mb-1">Время hub (источник истины для парка)</div>
        <div className="text-2xl font-semibold tabular-nums">
          {time ? new Date(time.now).toLocaleTimeString() : "—"}
        </div>
        <div className="text-xs text-white/50 mt-1">
          {time ? (
            <>
              {time.date} · {time.tz}
              {time.offsetSec !== 0 && (
                <span className="text-amber-300"> · сдвиг {time.offsetSec >= 0 ? "+" : ""}{time.offsetSec} с</span>
              )}
            </>
          ) : (
            "нет связи"
          )}
        </div>
      </div>

      {/* Форма настроек */}
      <div className="rounded border border-white/10 p-4 space-y-4">
        <label className="block">
          <span className="text-xs text-white/50">Таймзона парка (IANA)</span>
          <input
            className="mt-1 w-full bg-black/30 border border-white/10 rounded px-3 py-1.5 text-sm"
            list="tz-list"
            value={tz}
            onChange={(e) => setTz(e.target.value)}
            placeholder="Asia/Almaty"
          />
          <datalist id="tz-list">
            {COMMON_TZ.map((z) => (
              <option key={z} value={z} />
            ))}
          </datalist>
        </label>

        <label className="block">
          <span className="text-xs text-white/50">Коррекция часов (секунды, знаковая)</span>
          <input
            type="number"
            className="mt-1 w-full bg-black/30 border border-white/10 rounded px-3 py-1.5 text-sm tabular-nums"
            value={offsetSec}
            onChange={(e) => setOffsetSec(Math.trunc(Number(e.target.value) || 0))}
          />
          <span className="text-[11px] text-white/30">
            Сдвиг системных часов hub. Для теста ролловера/расхождения часов машины.
          </span>
        </label>

        <label className="block">
          <span className="text-xs text-white/50">…или поставить часы hub на время</span>
          <input
            type="time"
            className="mt-1 bg-black/30 border border-white/10 rounded px-3 py-1.5 text-sm"
            onChange={(e) => pinToLocalTime(e.target.value)}
          />
          <span className="text-[11px] text-white/30 ml-2">пересчитает коррекцию в секундах</span>
        </label>

        <div className="border-t border-white/10 pt-4">
          <div className="text-xs font-semibold text-white/50 mb-3">Pull-раздача (spec_7.2)</div>

          <label className="block mb-3">
            <span className="text-xs text-white/50">Публичный URL hub</span>
            <input
              className="mt-1 w-full bg-black/30 border border-white/10 rounded px-3 py-1.5 text-sm font-mono"
              value={publicBaseUrl}
              onChange={(e) => setPublicBaseUrl(e.target.value)}
              placeholder="https://hub.example.com"
            />
            <span className="text-[11px] text-white/30">
              Абсолютные ссылки на медиа в манифесте плана. Пусто — плеер резолвит путь сам.
            </span>
          </label>

          <label className="block">
            <span className="text-xs text-white/50">Горизонт плана (дней, включая сегодня)</span>
            <input
              type="number"
              min={1}
              max={31}
              className="mt-1 w-full bg-black/30 border border-white/10 rounded px-3 py-1.5 text-sm tabular-nums"
              value={planHorizonDays}
              onChange={(e) => setPlanHorizonDays(Math.trunc(Number(e.target.value) || 8))}
            />
            <span className="text-[11px] text-white/30">Сколько дней отдаёт GET /players/&#123;id&#125;/plan. По умолчанию 8 (сегодня + 7).</span>
          </label>
        </div>

        <div className="flex items-center gap-3 pt-1">
          <button className="btn-sky" disabled={saving} onClick={save}>
            {saving ? "Сохраняю…" : "Сохранить"}
          </button>
          {ok && <span className="text-xs text-emerald-300">сохранено</span>}
          {err && <span className="text-xs text-rose-400 break-all">{err}</span>}
        </div>
      </div>
    </section>
  );
}

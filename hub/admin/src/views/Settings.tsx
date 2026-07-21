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
    <section className="max-w-[680px]">
      <div className="marker">
        Часы хаба<span className="marker-ord">01</span>
      </div>

      {/* Живые часы hub */}
      <div className="panel panel-accent mb-8">
        <div className="label">Время hub · источник истины для парка</div>
        <div className="metric">
          {time ? new Date(time.now).toLocaleTimeString() : "—"}
        </div>
        <div className="hint">
          {time ? (
            <>
              {time.date} · {time.tz}
              {time.offsetSec !== 0 && (
                <span className="text-[var(--warning)]"> · сдвиг {time.offsetSec >= 0 ? "+" : ""}{time.offsetSec} с</span>
              )}
            </>
          ) : (
            "нет связи"
          )}
        </div>
      </div>

      {/* Форма настроек */}
      <div className="">
        <div className="marker">
          Время<span className="marker-ord">02</span>
        </div>
        <label className="block mb-5">
          <span className="label">Таймзона парка (IANA)</span>
          <input
            className="input font-mono"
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

        <label className="block mb-5">
          <span className="label">Коррекция часов (секунды, знаковая)</span>
          <input
            type="number"
            className="input font-mono tabular-nums"
            value={offsetSec}
            onChange={(e) => setOffsetSec(Math.trunc(Number(e.target.value) || 0))}
          />
          <span className="hint block">
            Сдвиг системных часов hub. Для теста ролловера/расхождения часов машины.
          </span>
        </label>

        <label className="block mb-8">
          <span className="label">…или поставить часы hub на время</span>
          <input
            type="time"
            className="input font-mono w-40"
            onChange={(e) => pinToLocalTime(e.target.value)}
          />
          <span className="hint block">пересчитает коррекцию в секундах</span>
        </label>

        <div className="">
          <div className="marker">
            Pull-раздача<span className="marker-ord">03</span>
          </div>

          <label className="block mb-5">
            <span className="label">Публичный URL hub</span>
            <input
              className="input font-mono"
              value={publicBaseUrl}
              onChange={(e) => setPublicBaseUrl(e.target.value)}
              placeholder="https://hub.example.com"
            />
            <span className="hint block">
              Абсолютные ссылки на медиа в манифесте плана. Пусто — плеер резолвит путь сам.
            </span>
          </label>

          <label className="block">
            <span className="label">Горизонт плана (дней, включая сегодня)</span>
            <input
              type="number"
              min={1}
              max={31}
              className="input font-mono tabular-nums"
              value={planHorizonDays}
              onChange={(e) => setPlanHorizonDays(Math.trunc(Number(e.target.value) || 8))}
            />
            <span className="hint block">Сколько дней отдаёт GET /players/&#123;id&#125;/plan. По умолчанию 8 (сегодня + 7).</span>
          </label>
        </div>

        <div className="flex items-center gap-3.5 pt-8">
          <button className="btn-sky btn-lg" disabled={saving} onClick={save}>
            {saving ? "Сохраняю…" : "Сохранить"}
          </button>
          {ok && <span className="text-[11px] text-[var(--success)]">сохранено</span>}
          {err && <span className="text-[11px] text-[var(--danger)] break-all">{err}</span>}
        </div>
      </div>
    </section>
  );
}

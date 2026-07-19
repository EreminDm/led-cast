import type { MediaKind, ResolvedTempThreshold, ResolvedTimeSlot, ResolvedWidget, WeatherReading } from "./protocol";

// Виджет версии на рендерере (spec_15 §7): выбор конкретного ролика внутри выбранной
// по циклу версии. Сигнал time_of_day — местные часы; никакого внешнего сервиса.

// nowMinutes — минуты от полуночи (0..1439) в таймзоне tz (IANA) либо в локали
// устройства, если tz пуст/битая (spec_15 §6). Часы плеера синхронизированы с хабом
// (spec_7.1); `now` инъектируется в тестах.
export function nowMinutes(tz?: string, now: Date = new Date()): number {
  if (tz) {
    try {
      const parts = new Intl.DateTimeFormat("en-GB", {
        timeZone: tz,
        hour: "2-digit",
        minute: "2-digit",
        hourCycle: "h23",
      }).formatToParts(now);
      const h = Number(parts.find((p) => p.type === "hour")?.value ?? "NaN");
      const m = Number(parts.find((p) => p.type === "minute")?.value ?? "NaN");
      if (Number.isFinite(h) && Number.isFinite(m)) return (h % 24) * 60 + m;
    } catch {
      // неизвестная/битая таймзона → падаем на локаль устройства
    }
  }
  return now.getHours() * 60 + now.getMinutes();
}

// selectByTime — окно для минуты nowMin (spec_15 §3): полуинтервал [from,to) с
// учётом перехода через полночь (from>to → активно при now≥from ИЛИ now<to). Окна
// не пересекаются (валидация хаба) → совпадёт не более одного. Вне всех окон → null
// (вызывающий играет базовый ролик версии — база виджета). Возвращает весь слот
// (url/kind + assetId/ярлык для атрибуции §10).
export function selectByTime(w: ResolvedWidget, nowMin: number): ResolvedTimeSlot | null {
  const tod = w.timeOfDay;
  if (!tod) return null;
  for (const s of tod.slots) {
    const inWindow = s.fromMin < s.toMin ? nowMin >= s.fromMin && nowMin < s.toMin : nowMin >= s.fromMin || nowMin < s.toMin;
    if (inWindow) return s;
  }
  return null;
}

// --- температурный виджет (spec_14 §3): выбор по t° города ---

// Последние известные t° по городам (spec_14 §7/§8): обновляются поллером main.ts,
// читаются при выборе базы. screen-показание — для citySource=screen.
// Последние известные t° по городам (spec_14 §7/§8). Живёт в контексте зоны-iframe:
// parent (compositor) доставляет показания сюда сообщением setWeather (см. runtime.ts),
// выбор базы читает их здесь же. screen-показание — для citySource=screen.
let weatherReadings: WeatherReading[] = [];
export function setWeather(rs: WeatherReading[]): void {
  weatherReadings = rs ?? [];
}
function readings(): WeatherReading[] {
  return weatherReadings;
}

// weatherFor возвращает показание для виджета (spec_14 §3): screen → город экрана;
// fixed → город по имени (без учёта регистра). null = t° неизвестна.
function weatherFor(w: ResolvedWidget): WeatherReading | null {
  const t = w.temperature;
  if (!t) return null;
  if (t.citySource === "fixed" && t.fixedCity) {
    const key = t.fixedCity.trim().toLowerCase();
    return readings().find((r) => r.city.trim().toLowerCase() === key) ?? null;
  }
  return readings().find((r) => r.screen) ?? null;
}

// freshTempFor — свежая (не stale, не старше staleAfterMin) t° города виджета
// (spec_14 §3); null = t° неизвестна/устарела. Для выбора и для атрибуции (§10).
export function freshTempFor(w: ResolvedWidget, now: Date = new Date()): number | null {
  const t = w.temperature;
  if (!t) return null;
  const rd = weatherFor(w);
  if (!rd) return null;
  const obs = Date.parse(rd.observedAt);
  const ageMin = Number.isFinite(obs) ? (now.getTime() - obs) / 60000 : Infinity;
  const staleAfter = t.staleAfterMin > 0 ? t.staleAfterMin : 60;
  if (rd.stale || ageMin > staleAfter) return null;
  return rd.tempC;
}

// selectByTemp — ролик порога для текущей t° города (spec_14 §3): t° неизвестна или
// старше staleAfterMin → null (база версии); иначе ролик максимального порога с
// atOrAboveC ≤ t°; ниже первого порога → null. now инъектируется в тестах.
export function selectByTemp(
  w: ResolvedWidget,
  now: Date = new Date(),
): { url: string; kind: MediaKind; assetId: string; label?: string } | null {
  const t = w.temperature;
  if (!t) return null;
  const tempC = freshTempFor(w, now);
  if (tempC == null) return null; // t° неизвестна/устарела → база
  const rd = { tempC };
  let best: ResolvedTempThreshold | null = null;
  for (const th of t.thresholds) {
    if (th.atOrAboveC <= rd.tempC && (best === null || th.atOrAboveC >= best.atOrAboveC)) {
      best = th;
    }
  }
  if (!best) return null;
  return { url: best.url, kind: best.kind, assetId: best.assetId, label: best.label };
}

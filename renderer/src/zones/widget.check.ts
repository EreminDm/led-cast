// Верификация выбора ролика по времени (spec_15 §7). Чистая логика, без DOM —
// запускается Node напрямую (type stripping): `node src/zones/widget.check.ts`.
// Не входит в бандл (не entry), но типизируется вместе с src.
import type { MediaKind, ResolvedWidget } from "./protocol.ts";
import { nowMinutes, selectByTemp, selectByTime, setWeather } from "./widget.ts";

let failures = 0;
function check(name: string, cond: boolean): void {
  if (!cond) {
    failures++;
    console.error("FAIL:", name);
  } else {
    console.log("ok  :", name);
  }
}

const K: MediaKind = "video";
// Окна: 06:00–12:00 → r1, 12:00–18:00 → r2 (пример постановщика).
const day: ResolvedWidget = {
  type: "time_of_day",
  timeOfDay: {
    slots: [
      { fromMin: 360, toMin: 720, url: "r1", kind: K, assetId: "a-r1", label: "Утро" },
      { fromMin: 720, toMin: 1080, url: "r2", kind: K, assetId: "a-r2", label: "День" },
    ],
  },
};
const url = (w: ResolvedWidget, min: number) => selectByTime(w, min)?.url ?? null;

check("05:00 → база (null)", url(day, 300) === null);
check("06:00 → r1 (включительно)", url(day, 360) === "r1");
check("07:30 → r1", url(day, 450) === "r1");
check("11:59 → r1", url(day, 719) === "r1");
check("12:00 → r2 (стык, полуинтервал)", url(day, 720) === "r2");
check("13:10 → r2", url(day, 790) === "r2");
check("18:00 → база (конец исключён)", url(day, 1080) === null);
check("19:00 → база", url(day, 1140) === null);

// Окно через полночь: 22:00–06:00 → night.
const night: ResolvedWidget = {
  type: "time_of_day",
  timeOfDay: { slots: [{ fromMin: 1320, toMin: 360, url: "night", kind: K, assetId: "a-night", label: "Ночь" }] },
};
check("21:59 → база", url(night, 1319) === null);
check("22:00 → night", url(night, 1320) === "night");
check("00:00 → night", url(night, 0) === "night");
check("05:59 → night", url(night, 359) === "night");
check("06:00 → база", url(night, 360) === null);

// Атрибуция (spec_15 §10): выбранное окно несёт assetId + ярлык сыгравшего ролика.
const hit = selectByTime(day, 450);
check("атрибуция assetId окна", hit?.assetId === "a-r1");
check("атрибуция ярлык окна", hit?.label === "Утро");

// nowMinutes: таймзона экрана vs UTC на одном мгновении (полдень UTC).
const noonUTC = new Date("2026-07-18T12:00:00Z");
check("nowMinutes UTC полдень = 720", nowMinutes("UTC", noonUTC) === 720);
check("nowMinutes Almaty(+5) = 1020", nowMinutes("Asia/Almaty", noonUTC) === 1020);
check("nowMinutes битая tz → локаль (число)", Number.isFinite(nowMinutes("Not/AZone", noonUTC)));

// --- температурный виджет (spec_14 §3) ---
const tempW = (citySource: "screen" | "fixed", fixedCity?: string): ResolvedWidget => ({
  type: "temperature",
  temperature: {
    citySource,
    fixedCity,
    staleAfterMin: 60,
    thresholds: [
      { atOrAboveC: 20, url: "warm", kind: K, assetId: "a-warm", label: "Тепло" },
      { atOrAboveC: 30, url: "hot", kind: K, assetId: "a-hot", label: "Жара" },
    ],
  },
});
const nowT = new Date("2026-07-18T12:00:00Z");
const obs = "2026-07-18T11:55:00Z"; // 5 мин назад — свежо
const screenW = tempW("screen");

setWeather([{ city: "Almaty", tempC: 18, observedAt: obs, stale: false, screen: true }]);
check("18° → база (ниже первого порога)", selectByTemp(screenW, nowT) === null);
setWeather([{ city: "Almaty", tempC: 22, observedAt: obs, stale: false, screen: true }]);
check("22° → warm", selectByTemp(screenW, nowT)?.assetId === "a-warm");
setWeather([{ city: "Almaty", tempC: 33, observedAt: obs, stale: false, screen: true }]);
check("33° → hot", selectByTemp(screenW, nowT)?.assetId === "a-hot");
check("атрибуция ярлык порога", selectByTemp(screenW, nowT)?.label === "Жара");

// stale по возрасту наблюдения → база
setWeather([{ city: "Almaty", tempC: 33, observedAt: "2026-07-18T09:00:00Z", stale: false, screen: true }]);
check("t° старше staleAfterMin → база", selectByTemp(screenW, nowT) === null);
// stale-флаг сервиса → база
setWeather([{ city: "Almaty", tempC: 33, observedAt: obs, stale: true, screen: true }]);
check("stale-флаг → база", selectByTemp(screenW, nowT) === null);
// нет показаний → база
setWeather([]);
check("нет t° → база", selectByTemp(screenW, nowT) === null);

// fixed-город: берём по имени, а не экранное
const fixedW = tempW("fixed", "Shymkent");
setWeather([
  { city: "Almaty", tempC: 15, observedAt: obs, stale: false, screen: true },
  { city: "Shymkent", tempC: 31, observedAt: obs, stale: false, screen: false },
]);
check("fixed-город → его t° (hot)", selectByTemp(fixedW, nowT)?.assetId === "a-hot");

if (failures > 0) {
  throw new Error(`widget.check: ${failures} провал(ов)`);
}
console.log("\nwidget.check: все проверки пройдены");

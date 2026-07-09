// Info-зона (M2): живой виджет часов/даты. Время берём у плеера (/api/clock):
// в pull-режиме это время hub (offset к часам + TZ парка, §13.6) — часы на экране
// не зависят от того, верно ли выставлены часы/пояс на самой машине. Fallback,
// если плеер недоступен или работает без hub — локальные часы браузера.
const timeEl = document.getElementById("time")!;
const dateEl = document.getElementById("date")!;

let skewMs = 0; // serverNow − Date.now(): корректирует неверные системные часы
let tz = ""; // IANA-зона парка; "" → зона браузера
let fmtTime = buildFmt({ hour: "2-digit", minute: "2-digit", second: "2-digit" }, tz);
let fmtDate = buildFmt({ weekday: "long", day: "numeric", month: "long" }, tz);

// buildFmt строит форматтер в зоне zone; на битой зоне — падаем в зону браузера.
function buildFmt(opts: Intl.DateTimeFormatOptions, zone: string): Intl.DateTimeFormat {
  try {
    return new Intl.DateTimeFormat("ru-RU", zone ? { ...opts, timeZone: zone } : opts);
  } catch {
    return new Intl.DateTimeFormat("ru-RU", opts);
  }
}

// sync подтягивает время/зону у плеера: обновляет skew и (при смене) форматтеры.
async function sync(): Promise<void> {
  try {
    const r = await fetch("/api/clock", { cache: "no-store" });
    if (!r.ok) return;
    const c = (await r.json()) as { epochMs: number; tz: string };
    skewMs = c.epochMs - Date.now();
    const next = c.tz || "";
    if (next !== tz) {
      tz = next;
      fmtTime = buildFmt({ hour: "2-digit", minute: "2-digit", second: "2-digit" }, tz);
      fmtDate = buildFmt({ weekday: "long", day: "numeric", month: "long" }, tz);
    }
  } catch {
    // плеер недоступен — держим прежние skew/зону (или локальные, если ещё не синкались)
  }
}

function tick(): void {
  const now = new Date(Date.now() + skewMs);
  timeEl.textContent = fmtTime.format(now);
  dateEl.textContent = fmtDate.format(now);
}

void sync();
tick();
setInterval(tick, 1000);
setInterval(() => void sync(), 60_000); // корректируем дрейф и подхватываем смену TZ

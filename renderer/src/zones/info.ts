// Info-зона (M2): живой виджет часов/даты. Время — локальное (§13.6),
// без внешних API. Погода/пробки подключаются позже (источники — параметр §13).
const time = document.getElementById("time")!;
const date = document.getElementById("date")!;

const fmtTime = new Intl.DateTimeFormat("ru-RU", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});
const fmtDate = new Intl.DateTimeFormat("ru-RU", {
  weekday: "long",
  day: "numeric",
  month: "long",
});

function tick() {
  const now = new Date();
  time.textContent = fmtTime.format(now);
  date.textContent = fmtDate.format(now);
}

tick();
setInterval(tick, 1000);

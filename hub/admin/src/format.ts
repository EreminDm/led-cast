// Форматтеры для UI прогресса загрузки (spec_11).

// fmtBytes — человекочитаемый размер (Б/КБ/МБ/ГБ).
export function fmtBytes(n: number): string {
  if (!n || n < 0) return "0 Б";
  const u = ["Б", "КБ", "МБ", "ГБ", "ТБ"];
  const i = Math.min(u.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return `${(n / Math.pow(1024, i)).toFixed(i ? 1 : 0)} ${u[i]}`;
}

// fmtDur — длительность слота (секунды → «15с» / «1м 5с»).
export function fmtDur(sec: number): string {
  if (sec <= 0) return "—";
  if (sec < 60) return `${sec}с`;
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return s ? `${m}м ${s}с` : `${m}м`;
}

// fmtAge — возраст репорта (сек → «5с/3м/2ч»).
export function fmtAge(sec: number): string {
  if (sec < 60) return `${sec}с`;
  if (sec < 3600) return `${Math.floor(sec / 60)}м`;
  return `${Math.floor(sec / 3600)}ч`;
}

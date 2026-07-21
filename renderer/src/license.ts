// Уведомление о заблокированной лицензии (spec_17 §8.2, режим blackout).
//
// Показывается ТОЛЬКО когда владелец явно перевёл конкретную лицензию в режим
// `blackout`. По умолчанию действует `freeze`: план замораживается, а экран
// продолжает играть последнее, что успел применить, — ложное срабатывание не
// должно стоить клиенту эфира.
//
// Оверлей намеренно прост и полностью автономен: ни шрифтов с сети, ни
// изображений, ни анимации. Он должен нарисоваться на экране, который, возможно,
// уже неделю без интернета, и остаться читаемым с десяти метров.

export interface LicenseState {
  blocked: boolean;
  blackout: boolean;
  verdict?: string;
  message?: string;
  keyTail?: string;
  playerId?: string;
  expiresAt?: string;
}

const OVERLAY_ID = "ledcast-license-overlay";

// apply показывает или снимает уведомление.
export function applyLicenseState(state: LicenseState): void {
  const show = state.blocked && state.blackout;
  const existing = document.getElementById(OVERLAY_ID);

  if (!show) {
    existing?.remove();
    return;
  }
  if (existing) {
    fill(existing as HTMLElement, state);
    return;
  }
  const el = document.createElement("div");
  el.id = OVERLAY_ID;
  Object.assign(el.style, {
    position: "fixed",
    inset: "0",
    // Не чистый чёрный: на LED-панели чистый чёрный выглядит как погасший
    // модуль, и оператор пойдёт искать неисправность в железе.
    background: "#141619",
    color: "#e8eaed",
    display: "flex",
    flexDirection: "column",
    alignItems: "center",
    justifyContent: "center",
    gap: "2vh",
    padding: "4vw",
    textAlign: "center",
    fontFamily: "ui-sans-serif, system-ui, sans-serif",
    // Поверх всего, включая зоны-iframe и альфа-слои.
    zIndex: "2147483647",
  } as CSSStyleDeclaration);
  fill(el, state);
  document.body.appendChild(el);
}

function fill(el: HTMLElement, state: LicenseState): void {
  el.textContent = "";

  const title = document.createElement("div");
  Object.assign(title.style, {
    fontSize: "5vh",
    fontWeight: "700",
    letterSpacing: "-0.01em",
    color: "#ff3d24",
  } as CSSStyleDeclaration);
  title.textContent = "Показ приостановлен";
  el.appendChild(title);

  if (state.message) {
    const msg = document.createElement("div");
    Object.assign(msg.style, {
      fontSize: "2.6vh",
      maxWidth: "60ch",
      lineHeight: "1.4",
    } as CSSStyleDeclaration);
    msg.textContent = state.message;
    el.appendChild(msg);
  }

  // Экран и хвост ключа — то, что оператор назовёт по телефону. Полный ключ
  // не показываем: на фасаде его читать некому, а хвоста достаточно.
  const ident = document.createElement("div");
  Object.assign(ident.style, {
    fontSize: "2.2vh",
    fontFamily: "ui-monospace, monospace",
    color: "#8b9198",
    marginTop: "1vh",
  } as CSSStyleDeclaration);
  const parts: string[] = [];
  if (state.playerId) parts.push(state.playerId);
  if (state.keyTail) parts.push("лицензия …" + state.keyTail);
  ident.textContent = parts.join("  ·  ");
  el.appendChild(ident);
}

// Вход в хаб и обязательная смена временного пароля (spec_18 §7.1, §7.2).
//
// Словарь тот же, что и во всей админке (design/DESIGN.md, spec_16): графит,
// нулевой радиус, один тёплый красный акцент.
//
// ВАЖНО: всё, что здесь проверяется, проверяется и на сервере. Правила пароля
// продублированы в подсказке не как защита, а чтобы человек узнал требование
// ДО отправки формы, а не после отказа.

import { useState } from "react";
import { api, parseApiError, setCSRF } from "../api";

/** Login — экран входа. onDone получает признак «нужна смена пароля». */
export function Login({ onDone }: { onDone: (mustChange: boolean) => void }) {
  const [login, setLogin] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    try {
      const r = await api.login(login.trim(), password);
      setCSRF(r.csrf);
      onDone(r.mustChange);
    } catch (e) {
      const { code, message } = parseApiError(e);
      // Один и тот же текст на неверный логин и неверный пароль — сервер их и
      // не различает (§7.3). Отдельно только лимит попыток: человек должен
      // понять, что надо подождать, а не гадать.
      setErr(code === "RATE_LIMITED" ? message : "Неверный логин или пароль");
      setBusy(false);
    }
  };

  return (
    <AuthShell title="Вход">
      <form onSubmit={submit} className="flex flex-col gap-4">
        <Field label="Логин">
          <input
            className="input"
            value={login}
            onChange={(e) => setLogin(e.target.value)}
            autoFocus
            autoComplete="username"
          />
        </Field>
        <Field label="Пароль">
          <input
            className="input"
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
          />
        </Field>
        {err && <p className="auth-error">{err}</p>}
        <button className="btn-sky btn-lg mt-2" disabled={busy || !login || !password}>
          {busy ? "Проверяем…" : "Войти"}
        </button>
      </form>
      {/* Формы восстановления нет по решению §7.1: это поверхность атаки ради
          удобства, которое закрывается звонком. Говорим об этом прямо, чтобы
          человек не искал несуществующую ссылку. */}
      <p className="auth-note">Забыли пароль — обратитесь к поставщику: сброс делает он.</p>
    </AuthShell>
  );
}

/** ChangePassword — обязательная смена временного пароля при первом входе. */
export function ChangePassword({ onDone }: { onDone: () => void }) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    try {
      const r = await api.changePassword(current, next, confirm);
      // Сессия провёрнута — с ней провернулся и CSRF-токен (§7.2).
      setCSRF(r.csrf);
      onDone();
    } catch (e) {
      setErr(passwordError(e));
      setBusy(false);
    }
  };

  const tooShort = next.length > 0 && next.length < 12;
  const mismatch = confirm.length > 0 && next !== confirm;

  return (
    <AuthShell title="Смена пароля">
      <p className="auth-lead">
        Вы вошли по временному паролю. Задайте собственный — войти с временным
        больше не получится.
      </p>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <Field label="Временный пароль">
          <input
            className="input"
            type="password"
            value={current}
            onChange={(e) => setCurrent(e.target.value)}
            autoFocus
            autoComplete="current-password"
          />
        </Field>
        <Field label="Новый пароль" hint="не короче 12 символов">
          <input
            className="input"
            type="password"
            value={next}
            onChange={(e) => setNext(e.target.value)}
            autoComplete="new-password"
          />
          {tooShort && <p className="auth-hint-bad">ещё {12 - next.length} символов</p>}
        </Field>
        <Field label="Ещё раз">
          <input
            className="input"
            type="password"
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            autoComplete="new-password"
          />
          {mismatch && <p className="auth-hint-bad">не совпадает</p>}
        </Field>
        {err && <p className="auth-error">{err}</p>}
        <button
          className="btn-sky btn-lg mt-2"
          disabled={busy || !current || tooShort || mismatch || !confirm}
        >
          {busy ? "Сохраняем…" : "Задать пароль"}
        </button>
      </form>
      <p className="auth-note">
        Длина важнее состава: «сегодня вторник дождь» надёжнее, чем «Pa$$w0rd».
      </p>
    </AuthShell>
  );
}

/** passwordError переводит машинный код отказа в человеческую фразу. */
function passwordError(e: unknown): string {
  const { code, message } = parseApiError(e);
  switch (code) {
    case "PASSWORD_MISMATCH":
      return "Пароль и подтверждение не совпадают";
    case "PASSWORD_SHORT":
      return "Пароль должен быть не короче 12 символов";
    case "PASSWORD_SAME":
      return "Новый пароль совпадает с временным — придумайте другой";
    case "PASSWORD_OBVIOUS":
      return "Такой пароль слишком легко подобрать";
    case "UNAUTHORIZED":
      return "Временный пароль введён неверно";
    default:
      return message;
  }
}

/** AuthShell — общая рамка экранов входа: та же марка, что в сайдбаре. */
function AuthShell({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="auth-page">
      <div className="auth-card">
        <div className="auth-brand">
          <span className="sidebar-word">
            LEDCAST <b>HUB</b>
          </span>
        </div>
        <div className="seam" />
        <div className="marker auth-marker">{title}</div>
        {children}
      </div>
    </div>
  );
}

function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: React.ReactNode;
}) {
  return (
    <div>
      <label className="label">
        {label}
        {hint && <span className="auth-hint"> · {hint}</span>}
      </label>
      {children}
    </div>
  );
}

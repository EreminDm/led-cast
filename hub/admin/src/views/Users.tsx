// Пользователи клиента (spec_18 §9.3). Раздел виден только роли admin.
//
// Скрытие раздела в навигации — удобство, а не защита: сервер отвечает 403 на
// /api/users любому, кто не admin (§8). Здесь мы просто не показываем то, чем
// человек всё равно не сможет воспользоваться.

import { useCallback, useEffect, useState } from "react";
import { api, parseApiError } from "../api";
import type { NewUser, Role, TenantUser } from "../types";

const ROLE_LABEL: Record<Role, string> = {
  admin: "Администратор",
  operator: "Оператор",
  viewer: "Наблюдатель",
};

// Роли, которые admin клиента вправе выдать. Второго admin в этом списке нет
// намеренно (§9.3, правило 1): его заводит только владелец.
const GRANTABLE: { role: Role; hint: string }[] = [
  { role: "operator", hint: "кампании, партнёры, медиатека, раздача" },
  { role: "viewer", hint: "только просмотр, без единой правки" },
];

export function Users({ meId }: { meId: string }) {
  const [users, setUsers] = useState<TenantUser[]>([]);
  const [err, setErr] = useState("");
  const [adding, setAdding] = useState(false);
  // issued — только что выданный временный пароль. Показывается ОДИН раз
  // (§9.1): в базе лежит только хэш, вернуться к нему нельзя.
  const [issued, setIssued] = useState<{ login: string; password: string } | null>(null);

  const refresh = useCallback(async () => {
    try {
      setUsers(await api.users());
      setErr("");
    } catch (e) {
      setErr(parseApiError(e).message);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const act = async (fn: () => Promise<unknown>) => {
    try {
      await fn();
      setErr("");
      await refresh();
    } catch (e) {
      setErr(userError(e));
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="marker">
        Учётные записи<span className="marker-ord">01</span>
        <button className="btn-sky btn-lg marker-action" onClick={() => setAdding(true)}>
          + Учётка
        </button>
      </div>

      {err && <div className="alert">{err}</div>}

      {issued && (
        <OneTimePassword
          login={issued.login}
          password={issued.password}
          onClose={() => setIssued(null)}
        />
      )}

      <div className="table-box">
        <table className="data">
          <thead>
            <tr>
              <th>Логин</th>
              <th>Роль</th>
              <th>Статус</th>
              <th>Кем заведён</th>
              <th>Последний вход</th>
              <th> </th>
            </tr>
          </thead>
          <tbody>
            {users.map((u) => (
              <tr key={u.id}>
                <td className="font-mono">{u.login}</td>
                <td>{ROLE_LABEL[u.role]}</td>
                <td>
                  <span className={u.status === "active" ? "" : "text-[var(--text-muted)]"}>
                    {u.status === "active" ? "активна" : "отключена"}
                  </span>
                  {u.mustChange && <span className="u-flag">нужна смена пароля</span>}
                </td>
                <td>{u.origin === "superadmin" ? "поставщик" : "вы"}</td>
                {/* «Никогда» — отдельное состояние, а не пустая дата: оно
                    отвечает на вопрос «я выдал пароль, они начали работать?»,
                    который возникает в первый же день (§9.1). */}
                <td>{u.lastLoginAt ? u.lastLoginAt.slice(0, 16).replace("T", " ") : "никогда"}</td>
                <td>
                  {u.id !== meId && u.origin === "tenant" && u.role !== "admin" ? (
                    <div className="flex gap-2 justify-end">
                      <button
                        className="btn-ghost"
                        onClick={() =>
                          act(async () => {
                            const r = await api.resetUser(u.id);
                            setIssued({ login: r.login, password: r.tempPassword });
                          })
                        }
                      >
                        Сбросить пароль
                      </button>
                      <button
                        className="btn-ghost"
                        onClick={() =>
                          act(() =>
                            api.setUserStatus(u.id, u.status === "active" ? "disabled" : "active"),
                          )
                        }
                      >
                        {u.status === "active" ? "Отключить" : "Включить"}
                      </button>
                    </div>
                  ) : (
                    // Себя и учётки поставщика не трогаем — это не ограничение
                    // интерфейса, а правило §9.3, проверяемое на сервере.
                    <span className="u-note">{u.id === meId ? "это вы" : "у поставщика"}</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {adding && (
        <AddUser
          onClose={() => setAdding(false)}
          onCreated={(n) => {
            setAdding(false);
            setIssued({ login: n.login, password: n.tempPassword });
            void refresh();
          }}
        />
      )}
    </div>
  );
}

/** OneTimePassword — временный пароль крупно и один раз (§9.1). */
function OneTimePassword({
  login,
  password,
  onClose,
}: {
  login: string;
  password: string;
  onClose: () => void;
}) {
  return (
    <div className="onetime">
      <div className="marker">Временный пароль · {login}</div>
      <div className="onetime-value">{password}</div>
      <p className="onetime-note">
        Показан один раз и нигде не сохранён — передайте его сотруднику сейчас.
        При первом входе система потребует задать собственный. Потеряли — только
        новый сброс.
      </p>
      <div className="flex gap-2">
        <button className="btn-ghost" onClick={() => void navigator.clipboard?.writeText(password)}>
          Скопировать
        </button>
        <button className="btn-sky" onClick={onClose}>
          Записал
        </button>
      </div>
    </div>
  );
}

function AddUser({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (n: NewUser) => void;
}) {
  const [login, setLogin] = useState("");
  const [role, setRole] = useState<Role>("operator");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  const submit = async () => {
    setBusy(true);
    setErr("");
    try {
      onCreated(await api.createUser(login.trim().toLowerCase(), role));
    } catch (e) {
      setErr(userError(e));
      setBusy(false);
    }
  };

  return (
    <div className="table-box p-5 flex flex-col gap-4">
      <div className="marker">Новая учётная запись<span className="marker-ord">02</span></div>
      <div>
        <label className="label">Логин</label>
        <input className="input" value={login} onChange={(e) => setLogin(e.target.value)} autoFocus />
      </div>
      <div>
        <label className="label">Роль</label>
        <div className="flex flex-col gap-2">
          {GRANTABLE.map((g) => (
            <label key={g.role} className="flex items-baseline gap-2">
              <input
                type="radio"
                checked={role === g.role}
                onChange={() => setRole(g.role)}
              />
              <span>{ROLE_LABEL[g.role]}</span>
              <span className="u-note">{g.hint}</span>
            </label>
          ))}
        </div>
        <p className="u-note mt-2">
          Администратора заводит поставщик: у него доступ к секретам экранов.
        </p>
      </div>
      {err && <p className="auth-error">{err}</p>}
      <div className="flex gap-2">
        <button className="btn-sky btn-lg" disabled={busy || !login.trim()} onClick={submit}>
          {busy ? "Создаём…" : "Создать"}
        </button>
        <button className="btn-ghost btn-lg" onClick={onClose}>
          Отмена
        </button>
      </div>
    </div>
  );
}

function userError(e: unknown): string {
  const { code, message } = parseApiError(e);
  switch (code) {
    case "LOGIN_TAKEN":
      return "Такой логин уже занят — придумайте другой";
    case "ROLE_TOO_HIGH":
      return "Эту учётную запись меняет только поставщик";
    case "SELF":
      return "Свою учётную запись менять нельзя — обратитесь к поставщику";
    case "BAD_LOGIN":
      return "Логин обязателен";
    default:
      return message;
  }
}


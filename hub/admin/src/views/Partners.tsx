import { useCallback, useEffect, useState } from "react";
import { api, mediaUrl, parseApiError } from "../api";
import { useCan } from "../role";
import type { Asset, Partner } from "../types";
import { Field } from "./Players";

// Псевдо-партнёр для legacy-ассетов без владельца (spec_6 §4.5): в кампаниях
// они не предлагаются, здесь их можно удалить или перезалить под партнёром.
const LEGACY = "__legacy__";

// Раздел «Партнёры» (spec_6 §9.1, шаг 2 алгоритма): сверху создание партнёра,
// ниже три колонки — партнёры / ролики выбранного / предпросмотр кликнутого.
export function Partners() {
  // Партнёры и медиатека — операционка (spec_18 §8): наблюдатель только смотрит.
  const canOperate = useCan("operator");
  const [partners, setPartners] = useState<Partner[]>([]);
  const [selected, setSelected] = useState("");
  const [assets, setAssets] = useState<Asset[]>([]);
  const [legacyCount, setLegacyCount] = useState(0);
  const [preview, setPreview] = useState<Asset | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  const refreshPartners = useCallback(async () => {
    try {
      const [ps, all] = await Promise.all([api.partners(), api.assets()]);
      setPartners(ps);
      setLegacyCount(all.filter((a) => !a.partnerId).length);
      setSelected((cur) => (cur === LEGACY || (cur && ps.some((p) => p.id === cur)) ? cur : (ps[0]?.id ?? "")));
    } catch (e) {
      setErr(parseApiError(e).message);
    }
  }, []);
  useEffect(() => {
    void refreshPartners();
  }, [refreshPartners]);

  const refreshAssets = useCallback(async (partnerId: string) => {
    if (!partnerId) {
      setAssets([]);
      return;
    }
    try {
      if (partnerId === LEGACY) {
        const all = await api.assets();
        const legacy = all.filter((a) => !a.partnerId);
        setAssets(legacy);
        setLegacyCount(legacy.length);
      } else {
        setAssets(await api.partnerAssets(partnerId));
      }
    } catch (e) {
      setErr(parseApiError(e).message);
    }
  }, []);
  useEffect(() => {
    setPreview(null);
    void refreshAssets(selected);
  }, [selected, refreshAssets]);

  async function run(fn: () => Promise<unknown>) {
    setErr("");
    try {
      await fn();
    } catch (e) {
      setErr(parseApiError(e).message);
    }
  }

  async function upload(files: FileList | null) {
    if (!files || files.length === 0 || !selected) return;
    setBusy(true);
    setErr("");
    try {
      for (const f of Array.from(files)) await api.uploadAsset(f, selected);
      await refreshAssets(selected);
    } catch (e) {
      setErr(parseApiError(e).message);
    } finally {
      setBusy(false);
    }
  }

  const current = partners.find((p) => p.id === selected);

  return (
    <div className="space-y-6">
      {/* Шаг 1: создать партнёра. Наблюдателю формы не показываем — сервер
          всё равно ответит 403 (spec_18 §8). */}
      {canOperate && (
        <CreatePartner
          onCreate={(p) =>
            run(async () => {
              await api.savePartner(p);
              await refreshPartners();
              setSelected(p.id);
            })
          }
        />
      )}
      {err && <div className="alert">{err}</div>}

      {/* Шаг 2: работа с существующими — партнёры / ролики / предпросмотр */}
      <div className="marker">
        Каталог<span className="marker-ord">02</span>
      </div>
      <div className="grid lg:grid-cols-[15rem_1fr_21rem] gap-6 items-start">
        <section className="panel-box">
          <h2 className="panel-head">
            Партнёры · {String(partners.length).padStart(2, "0")}
          </h2>
          <div className="max-h-96 overflow-y-auto">
            {partners.map((p) => (
              <div
                key={p.id}
                className={`list-row${p.id === selected ? " is-on" : ""}`}
                onClick={() => setSelected(p.id)}
              >
                <span className="min-w-0 flex-1 truncate text-[13px]">
                  {p.name} <span className="font-mono text-[11px] text-[var(--text-soft)]">{p.id}</span>
                </span>
                {canOperate && (
                <button
                  className="btn-danger shrink-0"
                  title="Удалить (только без роликов и кампаний)"
                  onClick={(e) => {
                    e.stopPropagation();
                    if (confirm(`Удалить партнёра ${p.name}?`)) run(async () => {
                      await api.deletePartner(p.id);
                      await refreshPartners();
                    });
                  }}
                >
                  ×
                </button>
                )}
              </div>
            ))}
            {legacyCount > 0 && (
              <div
                className={`list-row text-[13px] ${selected === LEGACY ? "is-legacy" : "text-[var(--warning)]"}`}
                title="Ролики, залитые до привязки к партнёрам: в кампаниях не предлагаются — удалите или перезалейте под партнёром"
                onClick={() => setSelected(LEGACY)}
              >
                Без партнёра ({legacyCount})
              </div>
            )}
            {partners.length === 0 && <div className="px-4 py-6 text-[13px] text-[var(--text-soft)]">Создайте первого партнёра выше.</div>}
          </div>
        </section>

        <section className="panel-box">
          <div className="panel-head">
            <h2 className="min-w-0 flex-1 truncate">
              Ролики {selected === LEGACY ? "· без партнёра" : current ? `· ${current.name}` : ""} · {String(assets.length).padStart(2, "0")}
            </h2>
            {canOperate && (
              <label className={`btn-sky cursor-pointer ${!selected || selected === LEGACY || busy ? "opacity-60 pointer-events-none" : ""}`}>
                {busy ? "Загрузка…" : "+ Ролик"}
                <input type="file" className="hidden" multiple onChange={(e) => upload(e.target.files)} />
              </label>
            )}
          </div>
          <div className="max-h-96 overflow-y-auto">
            {assets.map((a) => (
              <div
                key={a.id}
                className={`list-row${preview?.id === a.id ? " is-on" : ""}`}
                onClick={() => setPreview(a)}
              >
                {a.thumb ? (
                  <img src={mediaUrl(a.thumb)} alt="" className="thumb" />
                ) : (
                  <div className="thumb" />
                )}
                <span className="min-w-0 flex-1 truncate font-mono text-xs" title={a.name}>
                  {a.name}
                </span>
                <span className="chip shrink-0">{a.kind}</span>
                <span className="w-10 shrink-0 text-right font-mono text-xs tabular-nums text-[var(--text-muted)]">{a.durSec}с</span>
                {canOperate && (
                <button
                  className="btn-danger shrink-0"
                  title="Удалить (если не занят кампаниями)"
                  onClick={(e) => {
                    e.stopPropagation();
                    if (confirm(`Удалить ролик ${a.name}?`)) run(async () => {
                      await api.deleteAsset(a.id);
                      if (preview?.id === a.id) setPreview(null);
                      await refreshAssets(selected);
                    });
                  }}
                >
                  ×
                </button>
                )}
              </div>
            ))}
            {assets.length === 0 && (
              <div className="px-4 py-6 text-[13px] text-[var(--text-soft)]">
                {selected ? "Пусто — загрузите ролики этому партнёру." : "Выберите партнёра слева."}
              </div>
            )}
          </div>
        </section>

        <section className="panel-box">
          <h2 className="panel-head">Предпросмотр</h2>
          <div className="p-3.5">
            {preview ? (
              <div className="space-y-3.5">
                {preview.kind === "image" ? (
                  <img src={mediaUrl(preview.path)} alt={preview.name} className="w-full border border-[var(--line)] bg-[var(--surface-muted)]" />
                ) : (
                  <video key={preview.id} src={mediaUrl(preview.path)} className="w-full border border-[var(--line)] bg-[var(--surface-muted)]" controls autoPlay muted loop />
                )}
                <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 font-mono text-[11px] text-[var(--text-muted)]">
                  <dt className="text-[var(--text-soft)]">Имя</dt>
                  <dd className="truncate" title={preview.name}>{preview.name}</dd>
                  <dt className="text-[var(--text-soft)]">Тип</dt>
                  <dd>{preview.kind}</dd>
                  <dt className="text-[var(--text-soft)]">Показ</dt>
                  <dd>{preview.durSec} с{preview.kind === "image" ? " (авто для картинок)" : ""}</dd>
                  <dt className="text-[var(--text-soft)]">Разрешение</dt>
                  <dd>{preview.width}×{preview.height}</dd>
                  <dt className="text-[var(--text-soft)]">Размер</dt>
                  <dd>{(preview.size / 1024 / 1024).toFixed(1)} МБ</dd>
                </dl>
              </div>
            ) : (
              <div className="py-6 text-center text-[13px] text-[var(--text-soft)]">Кликните ролик в списке — здесь появится предпросмотр.</div>
            )}
          </div>
        </section>
      </div>
    </div>
  );
}

function CreatePartner({ onCreate }: { onCreate: (p: Partner) => void }) {
  const [id, setId] = useState("");
  const [name, setName] = useState("");
  return (
    <section>
      <div className="marker">
        Создать партнёра<span className="marker-ord">01</span>
      </div>
      <div className="panel-box flex-row items-end gap-4 p-[18px_20px]">
        <Field label="id">
          <input className="input font-mono w-60" placeholder="partner-01" value={id} onChange={(e) => setId(e.target.value.trim())} />
        </Field>
        <Field label="Название">
          <input className="input" placeholder="Название партнёра" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <button
          className="btn-sky btn-lg whitespace-nowrap"
          disabled={!id || !name}
          onClick={() => {
            onCreate({ id, name });
            setId("");
            setName("");
          }}
        >
          + Добавить
        </button>
      </div>
    </section>
  );
}

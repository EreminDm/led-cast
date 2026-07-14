import { useCallback, useEffect, useState } from "react";
import { api, mediaUrl, parseApiError } from "../api";
import type { Asset, Partner } from "../types";
import { Field } from "./Players";

// Псевдо-партнёр для legacy-ассетов без владельца (spec_6 §4.5): в кампаниях
// они не предлагаются, здесь их можно удалить или перезалить под партнёром.
const LEGACY = "__legacy__";

// Раздел «Партнёры» (spec_6 §9.1, шаг 2 алгоритма): сверху создание партнёра,
// ниже три колонки — партнёры / ролики выбранного / предпросмотр кликнутого.
export function Partners() {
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
      {/* Шаг 1: создать партнёра */}
      <CreatePartner
        onCreate={(p) =>
          run(async () => {
            await api.savePartner(p);
            await refreshPartners();
            setSelected(p.id);
          })
        }
      />
      {err && <div className="text-xs text-rose-400 break-words">{err}</div>}

      {/* Шаг 2: работа с существующими — партнёры / ролики / предпросмотр */}
      <div className="grid lg:grid-cols-[16rem_1fr_24rem] gap-6 items-start">
        <section className="rounded border border-white/10">
          <h2 className="text-sm font-semibold text-white/70 px-3 py-2 border-b border-white/10">
            Партнёры ({partners.length})
          </h2>
          <div className="max-h-96 overflow-y-auto">
            {partners.map((p) => (
              <div
                key={p.id}
                className={`flex items-center justify-between px-3 py-2 cursor-pointer text-sm ${
                  p.id === selected ? "bg-sky-600/20 text-white" : "text-white/70 hover:bg-white/5"
                }`}
                onClick={() => setSelected(p.id)}
              >
                <span className="truncate">
                  {p.name} <span className="text-white/30 text-xs">({p.id})</span>
                </span>
                <button
                  className="text-white/30 hover:text-rose-400 ml-2"
                  title="Удалить (только без роликов и кампаний)"
                  onClick={(e) => {
                    e.stopPropagation();
                    if (confirm(`Удалить партнёра ${p.name}?`)) run(async () => {
                      await api.deletePartner(p.id);
                      await refreshPartners();
                    });
                  }}
                >
                  ✕
                </button>
              </div>
            ))}
            {legacyCount > 0 && (
              <div
                className={`px-3 py-2 cursor-pointer text-sm border-t border-white/10 ${
                  selected === LEGACY ? "bg-amber-600/20 text-amber-200" : "text-amber-400/70 hover:bg-white/5"
                }`}
                title="Ролики, залитые до привязки к партнёрам: в кампаниях не предлагаются — удалите или перезалейте под партнёром"
                onClick={() => setSelected(LEGACY)}
              >
                Без партнёра ({legacyCount})
              </div>
            )}
            {partners.length === 0 && <div className="px-3 py-6 text-xs text-white/30">Создайте первого партнёра выше.</div>}
          </div>
        </section>

        <section className="rounded border border-white/10">
          <div className="flex items-center justify-between px-3 py-2 border-b border-white/10">
            <h2 className="text-sm font-semibold text-white/70">
              Ролики {selected === LEGACY ? "— без партнёра" : current ? `— ${current.name}` : ""} ({assets.length})
            </h2>
            <label className={`btn-sky cursor-pointer ${!selected || selected === LEGACY || busy ? "opacity-50 pointer-events-none" : ""}`}>
              {busy ? "Загрузка…" : "+ Ролик"}
              <input type="file" className="hidden" multiple onChange={(e) => upload(e.target.files)} />
            </label>
          </div>
          <div className="max-h-96 overflow-y-auto">
            {assets.map((a) => (
              <div
                key={a.id}
                className={`flex items-center gap-3 px-3 py-2 cursor-pointer text-sm border-t border-white/5 first:border-t-0 ${
                  preview?.id === a.id ? "bg-sky-600/15" : "hover:bg-white/5"
                }`}
                onClick={() => setPreview(a)}
              >
                {a.thumb ? (
                  <img src={mediaUrl(a.thumb)} alt="" className="w-12 h-8 object-cover rounded bg-black shrink-0" />
                ) : (
                  <div className="w-12 h-8 rounded bg-white/5 shrink-0" />
                )}
                <span className="flex-1 truncate" title={a.name}>
                  {a.name}
                </span>
                <span className="px-1.5 py-0.5 rounded text-[11px] bg-white/10 text-white/60 shrink-0">{a.kind}</span>
                <span className="tabular-nums text-white/60 w-10 text-right shrink-0">{a.durSec}с</span>
                <button
                  className="text-white/30 hover:text-rose-400 shrink-0"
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
                  ✕
                </button>
              </div>
            ))}
            {assets.length === 0 && (
              <div className="px-3 py-6 text-xs text-white/30">
                {selected ? "Пусто — загрузите ролики этому партнёру." : "Выберите партнёра слева."}
              </div>
            )}
          </div>
        </section>

        <section className="rounded border border-white/10 p-3">
          <h2 className="text-sm font-semibold text-white/70 mb-2">Предпросмотр</h2>
          {preview ? (
            <div className="space-y-2">
              {preview.kind === "image" ? (
                <img src={mediaUrl(preview.path)} alt={preview.name} className="w-full rounded bg-black" />
              ) : (
                <video key={preview.id} src={mediaUrl(preview.path)} className="w-full rounded bg-black" controls autoPlay muted loop />
              )}
              <dl className="text-xs text-white/60 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
                <dt className="text-white/30">Имя</dt>
                <dd className="truncate" title={preview.name}>{preview.name}</dd>
                <dt className="text-white/30">Тип</dt>
                <dd>{preview.kind}</dd>
                <dt className="text-white/30">Показ</dt>
                <dd>{preview.durSec} с{preview.kind === "image" ? " (авто для картинок)" : ""}</dd>
                <dt className="text-white/30">Разрешение</dt>
                <dd>{preview.width}×{preview.height}</dd>
                <dt className="text-white/30">Размер</dt>
                <dd>{(preview.size / 1024 / 1024).toFixed(1)} МБ</dd>
              </dl>
            </div>
          ) : (
            <div className="text-xs text-white/30 py-6 text-center">Кликните ролик в списке — здесь появится предпросмотр.</div>
          )}
        </section>
      </div>
    </div>
  );
}

function CreatePartner({ onCreate }: { onCreate: (p: Partner) => void }) {
  const [id, setId] = useState("");
  const [name, setName] = useState("");
  return (
    <section className="rounded border border-white/10 p-3">
      <h2 className="text-sm font-semibold text-white/70 mb-2">Создать партнёра</h2>
      <div className="flex gap-2 items-end">
        <Field label="id">
          <input className="input font-mono" placeholder="partner-01" value={id} onChange={(e) => setId(e.target.value.trim())} />
        </Field>
        <Field label="Название">
          <input className="input" placeholder="Название партнёра" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <button
          className="btn-sky whitespace-nowrap"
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

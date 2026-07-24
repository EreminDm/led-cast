// Верификация перечисления ссылок плейлиста (spec_13 §5). Чистая логика, без DOM
// и без fetch — запускается Node напрямую: `node src/catalog.check.ts`.
//
// Зачем отдельный тест на, казалось бы, тривиальный сбор id: именно неполнота
// этого списка (в нём не было версий базы) держала экран на первой версии —
// докачанная вторая версия молча выпадала, потому что каталог не перечитывался.
// Тест стоит на страже каждой ветки ссылок: пропадёт любая — регрессия всплывёт
// здесь, а не на объекте.
import type { Asset, Playlist } from "./types.ts";
import { AssetCatalog, playlistAssetIds } from "./assets.ts";

let failures = 0;
function check(name: string, cond: boolean): void {
  if (!cond) {
    failures++;
    console.error("FAIL:", name);
  } else {
    console.log("ok  :", name);
  }
}
const has = (pl: Playlist, id: string) => playlistAssetIds(pl).includes(id);

// Ровно форма живого бага: один элемент, две версии базы. Обе обязаны попасть в
// список — иначе пропажу второй версии заметить нечем.
const twoVersions: Playlist = {
  id: "ad",
  loop: true,
  items: [
    {
      assetId: "v0",
      durSec: 10,
      fit: "cover",
      baseVersions: [{ assetId: "v0" }, { assetId: "v1" }],
    },
  ],
};
check("версия базы v0 перечислена", has(twoVersions, "v0"));
check("версия базы v1 перечислена (это и терялось)", has(twoVersions, "v1"));

// Все прочие ветки ссылок: legacy-оверлей, окна time_of_day и пороги temperature
// внутри версии, версии альфа-слоёв.
const everything: Playlist = {
  id: "ad",
  loop: true,
  items: [
    {
      assetId: "main",
      durSec: 10,
      fit: "cover",
      overlay: "ov",
      baseVersions: [
        {
          assetId: "base",
          widget: {
            type: "time_of_day",
            timeOfDay: { slots: [{ fromMin: 0, toMin: 60, assetId: "slot-a" }] },
          },
        },
        {
          assetId: "base-temp",
          widget: {
            type: "temperature",
            temperature: {
              citySource: "screen",
              thresholds: [{ atOrAboveC: 25, assetId: "thr-a" }],
              staleAfterMin: 60,
            },
          },
        },
      ],
      alpha: [{ placement: "fullscreen", versions: ["alpha-a", "alpha-b"] }],
    },
  ],
};
for (const id of ["main", "ov", "base", "slot-a", "base-temp", "thr-a", "alpha-a", "alpha-b"]) {
  check(`ссылка ${id} перечислена`, has(everything, id));
}

// Пустые/отсутствующие поля не роняют перечисление и не плодят пустых id.
const bare: Playlist = { id: "z", loop: false, items: [{ assetId: "solo", durSec: 8, fit: "contain" }] };
check("минимальный элемент → только его assetId", JSON.stringify(playlistAssetIds(bare)) === JSON.stringify(["solo"]));
check("пустой плейлист → пусто", playlistAssetIds({ id: "z", loop: false, items: [] }).length === 0);

// ── Поведение каталога: воспроизведение живого бага и его фикса ───────────────
// Сцена ровно как на объекте: каталог загружен, когда существовала только первая
// версия; вторая докачана позже и в каталог не попала.
const asset = (id: string): Asset => ({
  id,
  kind: "video",
  path: `lib/${id}.mp4`,
  thumb: "",
  width: 0,
  height: 0,
  durationS: 10,
  widgetUrl: "",
  createdAt: "2026-01-01T00:00:00Z",
});

const staleCatalog = new AssetCatalog();
staleCatalog.load([asset("v0")]); // v1 ещё не в каталоге

// Суть бага: элемент резолвится (по v0), число элементов сходится — старая
// проверка `resolved.items.length < playlist.items.length` пропуск НЕ видела.
const stale = staleCatalog.resolvePlaylist(twoVersions);
check("старая эвристика слепа: элемент резолвится, items не убыло",
  stale.items.length === twoVersions.items.length);
check("но вторая версия молча выпала: осталась одна", stale.items[0].baseVersions?.length === 1);
check("выпала именно v1, играется только v0", stale.items[0].baseVersions?.[0].assetId === "v0");

// Фикс: missingAssetIds смотрит внутрь элемента и ловит недостающую версию —
// это и есть сигнал перечитать каталог.
check("missingAssetIds ловит недостающую версию v1",
  JSON.stringify(staleCatalog.missingAssetIds(twoVersions)) === JSON.stringify(["v1"]));

// После перечитывания каталога (обе версии на месте) — пропаж нет и обе версии
// доезжают до ротации.
const fullCatalog = new AssetCatalog();
fullCatalog.load([asset("v0"), asset("v1")]);
check("полный каталог → пропаж нет", fullCatalog.missingAssetIds(twoVersions).length === 0);
const full = fullCatalog.resolvePlaylist(twoVersions);
check("полный каталог → обе версии доезжают", full.items[0].baseVersions?.length === 2);
check("порядок версий сохранён (v0, v1)",
  full.items[0].baseVersions?.map((v) => v.assetId).join(",") === "v0,v1");

if (failures > 0) {
  throw new Error(`catalog.check: ${failures} провал(ов)`);
}
console.log("\ncatalog.check: все проверки пройдены");

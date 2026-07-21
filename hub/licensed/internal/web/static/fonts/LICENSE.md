# Шрифты

Все три семейства — SIL Open Font License 1.1. Лицензия разрешает использование,
изменение и распространение (включая подрезку сабсетов) при условии, что уведомление
об авторстве едет вместе с файлами. Этот файл и есть уведомление; удалять его нельзя.

Полный текст: https://openfontlicense.org/

| Файлы | Семейство | Авторские права |
|---|---|---|
| `manrope-*.woff2` | Manrope | Copyright 2018 The Manrope Project Authors (https://github.com/sharpType/Manrope) |
| `robotomono-*.woff2` | Roboto Mono | Copyright 2015 The Roboto Mono Project Authors (https://github.com/googlefonts/robotomono) |
| `inter-fallback.woff2` | Inter | Copyright 2020 The Inter Project Authors (https://github.com/rsms/inter) |

## Почему здесь Inter, если основной шрифт — Manrope

Он закрывает две дыры, обе найдены проверкой таблицы `cmap`, а не глазами.

**Казахские буквы.** В Manrope физически нет десяти знаков: **Ғ ғ Қ қ Ң ң Ұ ұ Ә ә**. Город в
hub задаётся свободным вводом (`views/Players.tsx`, `views/Widgets.tsx`), сеть казахстанская,
поэтому «Қарағанды» и «Ақтөбе» оператор впишет неизбежно — и получит системную подмену посреди
слова, разную на разных машинах.

**Стрелки.** `→` (U+2192) отсутствует **в обоих** основных шрифтах, а стоит в десятке мест,
включая фразы для оператора: «вне окон → базовый ролик версии», «push (hub → экран)»,
«06:00–12:00 → Утренний». `↑ ↓` нет в Roboto Mono. Скриншоты этого не показывали — macOS
подставляет свои, и вёрстка выглядит целой на машине разработчика.

Отдельно: `✕` (U+2715) нет ни в Manrope, ни в Roboto Mono, ни в Inter. В коде он заменён на
`×` (U+00D7), который есть в обоих основных шрифтах. Долгосрочно кнопки-иконки должны стать
inline-SVG (`DESIGN.md § Icons`), и тогда вопрос снимется совсем.

`inter-fallback.woff2` — это Inter, подрезанный до шестнадцати знаков (4 КБ).
Он объявлен под именем `Manrope` с `unicode-range` только на них, поэтому весь остальной
текст его никогда не запрашивает. Inter выбран по метрикам: x-height 0.546 против 0.540 у
Manrope, капитель 0.728 против 0.720 — на стыке внутри слова заметен именно скачок роста
строчных, и он здесь минимальный.

## Как файлы получены

Сабсеты — с `fonts.gstatic.com` по CSS от `fonts.googleapis.com/css2` (кириллица,
кириллица-ext, латиница, латиница-ext; греческий и вьетнамский не берём). Все —
вариативные: одна ось `wght` вместо восьми статических файлов.

Запасной собран так:

```python
from fontTools.varLib import instancer
from fontTools.ttLib import TTFont
from fontTools.subset import Subsetter, Options

f = TTFont('Inter[opsz,wght].ttf')                       # google/fonts, ofl/inter
f = instancer.instantiateVariableFont(f, {'opsz': 14, 'wght': (400, 800)}, inplace=True)
opts = Options(); opts.layout_features = ['*']
s = Subsetter(options=opts)
s.populate(unicodes=[0x0492, 0x0493, 0x049A, 0x049B, 0x04A2,   # Ғғ Ққ Ңң
                     0x04A3, 0x04B0, 0x04B1, 0x04D8, 0x04D9,   # Ұұ Әә
                     0x2190, 0x2191, 0x2192, 0x2193,           # ← ↑ → ↓
                     0x21BB, 0x2713])                          # ↻ ✓
s.subset(f)
f.flavor = 'woff2'
f.save('inter-fallback.woff2')
```

**Как проверять, что дыр не осталось** (после любой правки текста с необычными знаками):

```python
from fontTools.ttLib import TTFont
import glob
need = '→←↑↓↻✓×°«»—·…'          # + всё, что появилось в интерфейсе
for fam, files in [('Manrope', glob.glob('manrope-*.woff2')),
                   ('Roboto Mono', glob.glob('robotomono-*.woff2')),
                   ('Inter', ['inter-fallback.woff2'])]:
    cm = set()
    for f in files:
        for t in TTFont(f)['cmap'].tables: cm |= set(t.cmap.keys())
    print(fam, 'нет:', ''.join(c for c in need if ord(c) not in cm) or '—')
```

Ось `opsz` прибита к 14: весь текст интерфейса мелкий. Ось `wght` оставлена диапазоном
400–800 — ровно те начертания, которые система использует.

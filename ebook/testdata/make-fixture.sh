#!/usr/bin/env bash
#
# Regenerates contract.docx, the fixture every converter test runs against.
#
# It is a real Word file produced by pandoc, not a hand-written approximation:
# the converter's whole job is reading real OOXML, and a synthetic fixture is
# exactly how the previous pipeline's broken parsers went unnoticed.
#
# One thing markdown cannot express is a line break inside a styled paragraph,
# which is how verse stanzas are written, so that part is patched into the
# OOXML afterwards.
#
# Usage: ./make-fixture.sh   (needs pandoc and python3)

set -euo pipefail
cd "$(dirname "$0")"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

python3 - "$TMP/fixture.png" <<'PY'
import sys, zlib, struct
def chunk(t, d):
    c = t + d
    return struct.pack('>I', len(d)) + c + struct.pack('>I', zlib.crc32(c) & 0xffffffff)
png = (b'\x89PNG\r\n\x1a\n'
       + chunk(b'IHDR', struct.pack('>IIBBBBB', 2, 2, 8, 2, 0, 0, 0))
       + chunk(b'IDAT', zlib.compress(b'\x00\xff\x00\x00\x00\x00\xff\x00\xff\x00\x00\x00'))
       + chunk(b'IEND', b''))
open(sys.argv[1], 'wb').write(png)
PY

cat > "$TMP/contract.md" <<'MDEOF'
::: {custom-style="Kolibër Dedikim"}
Për ata që lexojnë.
:::

::: {custom-style="Kolibër Epigraf"}
Libri është një kopsht që mbahet në xhep.
:::

::: {custom-style="Kolibër Burimi"}
Proverb arab
:::

::: {custom-style="Kolibër Parathënie"}
Parathënie
:::

Një parathënie e shkruar nga dikush tjetër, me një shënim në fund.[^1]

[^1]: Ky është shënimi i parë.

::: {custom-style="Kolibër Hyrje"}
Hyrje
:::

Hyrja e librit.

::: {custom-style="Kolibër Pjesë"}
Pjesa e parë
:::

# Kapitulli i parë

Paragrafi i parë me [ad hoc]{custom-style="Kolibër Latinisht"} dhe [p.sh.]{custom-style="Kolibër Shkurtim"} dhe [Ismail Kadare]{custom-style="Kolibër Emër"} dhe [kapitale të vogla]{.smallcaps}.

::: {custom-style="Kolibër Ndarje"}
* * *
:::

Pas ndarjes së skenës.

## Një nënndarje

::: {custom-style="Kolibër Varg"}
O malet e Shqipërisë
:::

::: {custom-style="Kolibër Varg"}
Strofa e dytë nis këtu
:::

::: {custom-style="Kolibër Citim"}
Paragrafi i parë i një citimi të gjatë.
:::

::: {custom-style="Kolibër Citim"}
Paragrafi i dytë i të njëjtit citim.
:::

::: {custom-style="Kolibër Burimi"}
Autori i cituar
:::

- Pika e parë
- Pika e dytë

1. Hapi një
2. Hapi dy

| Kolona A | Kolona B |
|---|---:|
| 1 | 2 |

![Një figurë me përshkrim të vërtetë](fixture.png)

# Kapitulli i dytë

::: {custom-style="Kolibër Nëntitull"}
Një nëntitull
:::

Kapitulli i dytë me një shënim tjetër.[^2]

[^2]: Ky është shënimi i dytë.

::: {custom-style="Kolibër Data"}
Tiranë, 3 mars 1968
:::

::: {custom-style="Kolibër Përshëndetje"}
I dashur mik,
:::

::: {custom-style="Kolibër Letër"}
Paragrafi i parë i letrës.
:::

::: {custom-style="Kolibër Letër"}
Paragrafi i dytë i letrës.
:::

::: {custom-style="Kolibër Nënshkrim"}
Yti, N.
:::

::: {custom-style="Kolibër Passhkrim"}
P.S. Të fala nga të gjithë.
:::

Një paragraf i zakonshëm pas letrës.

::: {custom-style="Kolibër Letër"}
Letra e dytë, krejt e ndarë nga e para.
:::

::: {custom-style="Kolibër Nënshkrim"}
Përsëri yti, N.
:::

::: {custom-style="Kolibër Personazh"}
HAMLETI
:::

::: {custom-style="Kolibër Didaskali"}
Hyn nga e majta.
:::

::: {custom-style="Kolibër Epilog"}
Epilogu
:::

Fundi i tregimit.

::: {custom-style="Kolibër Pasthënie"}
Pasthënie
:::

Një pasthënie nga redaktori.

::: {custom-style="Kolibër Shtojcë"}
Shtojca A
:::

Përmbajtja e shtojcës.

::: {custom-style="Kolibër Fjalorth"}
Fjalorth
:::

Termat e librit.

::: {custom-style="Kolibër Bibliografi"}
Bibliografia
:::

Burimet e përdorura.

::: {custom-style="Stil i Panjohur"}
Ky paragraf ka një stil që kontrata nuk e njeh.
:::
MDEOF

( cd "$TMP" && pandoc contract.md -o contract.docx )

# Verse: one paragraph is one stanza, its lines separated by Shift+Enter.
# Markdown has no way to say that, so it is written into the OOXML here.
UNPACK="$TMP/unpacked"
mkdir -p "$UNPACK"
( cd "$UNPACK" && unzip -q "$TMP/contract.docx" )

python3 - "$UNPACK/word/document.xml" <<'PY'
import sys
p = sys.argv[1]
d = open(p, encoding='utf-8').read()

def verse(text):
    return ('<w:p><w:pPr><w:pStyle w:val="KolibërVarg" /></w:pPr>'
            f'<w:r><w:t xml:space="preserve">{text}</w:t></w:r></w:p>')

def stanza(a, b):
    return ('<w:p><w:pPr><w:pStyle w:val="KolibërVarg" /></w:pPr>'
            f'<w:r><w:t xml:space="preserve">{a}</w:t></w:r>'
            '<w:r><w:br/></w:r>'
            f'<w:r><w:t xml:space="preserve">{b}</w:t></w:r></w:p>')

replacements = [
    (verse('O malet e Shqipërisë'),
     stanza('O malet e Shqipërisë', 'E ju o lisat’ e gjata')),
    (verse('Strofa e dytë nis këtu'),
     stanza('Strofa e dytë nis këtu', 'dhe vazhdon me këtë varg')),
]
for old, new in replacements:
    assert old in d, f'verse paragraph not found: {old[:60]}'
    d = d.replace(old, new, 1)

open(p, 'w', encoding='utf-8').write(d)
print('verse stanzas patched')
PY

( cd "$UNPACK" && zip -qXr "$TMP/out.docx" . )
mv "$TMP/out.docx" contract.docx
echo "wrote $(pwd)/contract.docx"

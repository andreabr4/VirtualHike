#!/usr/bin/env bash
# Genera build/arquitecturav2.svg (y .png) a partir de arquitecturav2.d2.
# Usa Carlito, de métricas idénticas a Calibri, para que el ajuste de líneas
# sea el mismo que tendrá el SVG al abrirse en Word con Calibri 12 pt.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p build

FONT_REGULAR="$(fc-match -f '%{file}' 'Carlito:style=Regular')"
FONT_BOLD="$(fc-match -f '%{file}' 'Carlito:style=Bold')"
FONT_ITALIC="$(fc-match -f '%{file}' 'Carlito:style=Italic')"

for f in "$FONT_REGULAR" "$FONT_BOLD" "$FONT_ITALIC"; do
  if [[ ! -f "$f" ]]; then
    echo "Falta la fuente Carlito (instálala en ~/.local/share/fonts/Carlito)" >&2
    exit 1
  fi
done

D2_ARGS=(
  --layout elk
  --pad 4
  --font-regular "$FONT_REGULAR"
  --font-bold "$FONT_BOLD"
  --font-italic "$FONT_ITALIC"
)

d2 "${D2_ARGS[@]}" arquitecturav2.d2 build/arquitecturav2.svg

# El SVG de D2 está en px CSS (12 px = 9 pt). Se pasa a puntos reales
# (1 unidad = 1 pt) para que font-size: 12 px equivalga a Calibri 12 pt,
# y se declara Calibri como familia principal (Carlito queda como reserva).
python3 - build/arquitecturav2.svg <<'PY'
import re
import sys
from pathlib import Path

path = Path(sys.argv[1])
svg = path.read_text(encoding="utf-8")

root = re.search(r'<svg\b[^>]*>', svg)
if not root:
    raise SystemExit("No se encontró la etiqueta <svg> raíz")

tag = root.group(0)
view_box = re.search(r'viewBox="0 0 ([0-9.]+) ([0-9.]+)"', tag)
if not view_box:
    raise SystemExit("No se encontró el viewBox del SVG")
width, height = view_box.groups()

new_tag = re.sub(r'\s(?:width|height|viewBox)="[^"]*"', '', tag)
new_tag = new_tag[:-1] + (
    f' width="{width}pt" height="{height}pt"'
    f' viewBox="0 0 {width} {height}">'
)
svg = svg[: root.start()] + new_tag + svg[root.end():]

def fix_font_rule(match: re.Match) -> str:
    selector, number, kind = match.groups()
    extra = ""
    if kind == "bold":
        extra = ";font-weight:700"
    elif kind == "italic":
        extra = ";font-style:italic"
    return (
        f'{selector}{{font-family:"Calibri",'
        f'"d2-{number}-font-{kind}",sans-serif{extra}}}'
    )

svg = re.sub(
    r'(\.d2-\d+\s+\.text(?:-[a-z]+)?)'
    r'\{font-family:d2-(\d+)-font-(regular|bold|italic|semibold)\}',
    fix_font_rule,
    svg,
)

# Atributo explícito para maximizar la compatibilidad con Word.
svg = svg.replace("<text ", '<text font-family="Calibri" ')

path.write_text(svg, encoding="utf-8")
PY

d2 "${D2_ARGS[@]}" arquitecturav2.d2 build/arquitecturav2.png

chmod 644 build/arquitecturav2.svg build/arquitecturav2.png
echo "Generados build/arquitecturav2.svg y build/arquitecturav2.png"

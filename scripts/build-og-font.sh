#!/bin/sh
# Run from the repository root. No build-time or runtime font tools required by Go.
set -eu
work=${1:-tmp/$(date +%F)-open-graph}
out=internal/og/fonts
mkdir -p "$work" "$out"
base=https://raw.githubusercontent.com/google/fonts/f8656d9819bfc7754f09a597410c58825a5efcfc/ofl/notosanssc
fetch() {
    if [ ! -f "$work/$1" ]; then
        curl -fLsS "$base/$2" -o "$work/$1"
    fi
    printf '%s  %s\n' "$3" "$work/$1" | shasum -a 256 -c -
}
fetch source.ttf 'NotoSansSC%5Bwght%5D.ttf' a3041811a78c361b1de50f953c805e0244951c21c5bd412f7232ef0d899af0da
fetch OFL.txt OFL.txt 1c05c68c34f9708415aada51f17e1b0092d2cea709bf4a94cd38114f9e73d7d9

uv run --no-project --with fonttools==4.59.2 python - "$work/source.ttf" "$out/gb2312.ttf" <<'PY'
import sys
from fontTools import subset
from fontTools.ttLib import TTFont
from fontTools.ttLib.scaleUpem import scale_upem
from fontTools.varLib.instancer import instantiateVariableFont

han = bytes(b for hi in range(0xb0, 0xf8) for lo in range(0xa1, 0xff)
            for b in (hi, lo)).decode("gb2312", "ignore")
assert len(set(han)) == 6763
font = TTFont(sys.argv[1], recalcTimestamp=False)
opts = subset.Options()
opts.hinting = False
opts.layout_features = []
sub = subset.Subsetter(options=opts)
sub.populate(text=han, unicodes=[*range(0x3000, 0x3040), *range(0xff01, 0xff60)])
sub.subset(font)
instantiateVariableFont(font, {"wght": 550}, inplace=True)
assert set(map(ord, han)) <= font.getBestCmap().keys()
# At card sizes 256 units per em retain subpixel precision.
scale_upem(font, 256)
font.save(sys.argv[2])
PY
sed 's/[[:blank:]]*$//' "$work/OFL.txt" > "$out/OFL.txt"

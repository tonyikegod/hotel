#!/usr/bin/env python3
"""pdffonts: make the fonts inside the PDFs (dev only, run once).

Text and figures are Source Sans 3: it has the naira sign, the dotted letters
of Yoruba and Igbo names, and digits of one width, so columns line up. Titles
are Outfit, the typeface of ghms.ng. Both are under the SIL Open Font License.

  npm pack @fontsource/source-sans-3 @fontsource/outfit   # unpack each into DIR/<name>
  python3 tools/pdffonts.py DIR
"""
import pathlib, shutil, sys, tempfile
from fontTools import merge, subset
from fontTools.ttLib import TTFont

src, out = pathlib.Path(sys.argv[1]), pathlib.Path(__file__).resolve().parent.parent / "internal/pdfdoc/fonts"
WANT = set(range(0x20, 0x7F)) | set(range(0xA0, 0x180)) | set(map(ord, "‘’‚“”„†‡•…‰‹›–—−€™₦→ẹẸọỌṣṢịỊụỤḿḾǹǸṅṄǎǍǐǑǒǔ")) | {0x300, 0x301, 0x304, 0x323}


def make(name, parts):
    tmp, seen, files = pathlib.Path(tempfile.mkdtemp()), set(), []
    for i, p in enumerate(parts):
        f = TTFont(p); f.flavor = None
        new = (set(f.getBestCmap()) & WANT) - seen; seen |= new
        if not new: continue
        o = subset.Options(); o.layout_features = []; o.hinting = False; o.name_IDs = [0, 1, 2, 13, 14]; o.notdef_outline = True
        s = subset.Subsetter(o); s.populate(unicodes=new); s.subset(f)
        files.append(str(tmp / f"{i}.ttf")); f.save(files[-1])
    f = merge.Merger().merge(files) if len(files) > 1 else TTFont(files[0])
    for t in ("GSUB", "GPOS", "GDEF", "DSIG", "STAT"):
        if t in f: del f[t]
    f.save(out / name)
    print(name, (out / name).stat().st_size, "bytes; missing:", "".join(sorted(chr(c) for c in WANT - seen)))


S = src / "source-sans-3/package/files"; T = src / "outfit/package/files"
for w, n in (("400", "text.ttf"), ("600", "bold.ttf")):
    make(n, [S / f"source-sans-3-{p}-{w}-normal.woff2" for p in ("latin", "latin-ext", "vietnamese", "extra") if (S / f"source-sans-3-{p}-{w}-normal.woff2").exists()])
make("title.ttf", [T / f"outfit-{p}-600-normal.woff2" for p in ("latin", "latin-ext")])
shutil.copy(src / "source-sans-3/package/LICENSE", out / "OFL-SourceSans3.txt"); shutil.copy(src / "outfit/package/LICENSE", out / "OFL-Outfit.txt")

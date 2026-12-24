#!/usr/bin/env bash
# Regenerates the committed fixtures with the formats' own tools (calibre,
# qpdf, reportlab, 7zip, rar, djvulibre, ffmpeg): the readers under test never
# write what they read. The book is two sentences, the comic three pages of
# one colour, the audio silence.
#
#   cd gopinfo/fileformat/testdata && ./gen.sh
#
# Damaged, DRM-protected and unusual files are built by the tests, from these
# or from nothing.
set -euo pipefail
cd "$(dirname "$0")"
here="$PWD"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export TZ=UTC QT_QPA_PLATFORM=offscreen
cd "$work"

cat >book.html <<'HTML'
<html><head><title>A short book</title></head><body><h1>One</h1><p>It began.</p><h1>Two</h1><p>It ended.</p></body></html>
HTML
convert() { ebook-convert "$@" >/dev/null; }
convert book.html "$here/book.epub" --no-default-epub-cover
convert "$here/book.epub" "$here/old.mobi" --mobi-file-type old
convert "$here/book.epub" "$here/both.mobi" --mobi-file-type both
convert "$here/book.epub" "$here/book.azw3"
convert "$here/book.epub" "$here/book.fb2"
convert "$here/book.epub" "$here/book.lit"
convert "$here/book.epub" palmdoc.pdb --format=doc
mv palmdoc.pdb "$here/palmdoc.prc"

python3 - <<'PY'
from PIL import Image
from reportlab.pdfgen import canvas

for i, c in enumerate([(200, 30, 30), (30, 200, 30), (30, 30, 200)], 1):
    Image.new("RGB", (16, 24), c).save(f"p{i}.jpg")
Image.new("RGB", (16, 24), (9, 9, 9)).save("p.ppm")
c = canvas.Canvas("plain.pdf", invariant=1)
c.drawString(72, 720, "A short book")
c.save()
c = canvas.Canvas("titled.pdf", invariant=1)
c.setTitle("Повість (in two sentences) \U0001f4d6")
c.setAuthor("Zoë Šašek\u2013Łuk")
c.drawString(72, 720, "A short book")
c.save()
PY
cp titled.pdf "$here/titled.pdf"
cp plain.pdf "$here/plain.pdf"
qpdf --deterministic-id --linearize plain.pdf "$here/linearised.pdf"
qpdf --deterministic-id --object-streams=generate plain.pdf "$here/xref-stream.pdf"
qpdf --encrypt "" owner 256 -- plain.pdf "$here/encrypted.pdf"
qpdf --object-streams=generate --encrypt "" owner 256 -- plain.pdf "$here/encrypted-xref-stream.pdf"
qpdf --linearize --object-streams=generate --encrypt "" owner 256 -- plain.pdf "$here/encrypted-linearised.pdf"

printf '<ComicInfo/>\n' >ComicInfo.xml
pages=(p1.jpg p2.jpg p3.jpg ComicInfo.xml)
rm -f "$here"/*.cb?
zip -qX "$here/comic.cbz" "${pages[@]}"
zip -qX -P secret "$here/encrypted.cbz" "${pages[@]}"
7z a -bd "$here/comic.cb7" "${pages[@]}" >/dev/null
7z a -bd -mx0 -mhc=off "$here/stored.cb7" "${pages[@]}" >/dev/null
mkdir -p pages/empty && cp p2.jpg pages/ && : >pages/empty.txt
7z a -bd "$here/folders.cb7" p1.jpg pages >/dev/null
7z a -bd -psecret "$here/encrypted.cb7" "${pages[@]}" >/dev/null
7z a -bd -psecret -mhe=on "$here/encrypted-names.cb7" "${pages[@]}" >/dev/null
rar a -idq "$here/comic.cbr" "${pages[@]}"
rar a -idq -m0 "$here/stored.cbr" "${pages[@]}"
rar a -idq -psecret "$here/encrypted.cbr" "${pages[@]}"
rar a -idq -hpsecret "$here/encrypted-names.cbr" "${pages[@]}"

# what 7-Zip packs a directory with, at a length no comic's needs
seq 1 4000 | xz --format=lzma >"$here/numbers.lzma"

c44 p.ppm page.djvu
cp page.djvu page2.djvu
djvm -c "$here/book.djvu" page.djvu page2.djvu
cp page.djvu "$here/page.djvu"

silence() { ffmpeg -loglevel error -y -f lavfi -i anullsrc=r=22050:cl=mono -t "$1" "${@:2}"; }
silence 0.5 -c:a aac -b:a 16k -f ipod "$here/ffmpeg.m4b"
silence 0.5 -c:a aac -b:a 16k -f ipod -brand 'M4B ' "$here/book.m4b"
silence 3 -c:a libmp3lame -b:a 16k "$here/book.mp3"

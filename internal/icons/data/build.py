# Packs @mdi/svg into one compressed file the binary can carry: every icon's
# path data, plus the words worth searching it by.
import gzip, json, os, re, sys

src = sys.argv[1]
out = sys.argv[2]

meta = {m["name"]: m for m in json.load(open(os.path.join(src, "meta.json")))}
path_of = re.compile(r'<path d="([^"]+)"')

icons = {}
for name in sorted(meta):
    f = os.path.join(src, "svg", name + ".svg")
    if not os.path.exists(f):
        continue
    found = path_of.findall(open(f).read())
    if len(found) != 1:
        print("skipped (not a single path):", name)
        continue
    icons[name] = found[0]

# The words each icon answers to, beyond its own name: the aliases it used to
# be called and the categories it was filed under. Stored once, as a list per
# icon, so the search can be a plain substring match.
terms = {}
for name in icons:
    m = meta[name]
    words = set(m.get("aliases") or [])
    for tag in m.get("tags") or []:
        for part in re.split(r"[^a-z0-9]+", tag.lower()):
            if len(part) > 2:
                words.add(part)
    words.discard(name)
    if words:
        terms[name] = sorted(words)

body = json.dumps({"icons": icons, "terms": terms}, separators=(",", ":"))
with gzip.open(out, "wt", compresslevel=9) as fh:
    fh.write(body)
print(f"иконок: {len(icons)}, с доп. словами: {len(terms)}")
print(f"json: {len(body)/1e6:.1f} МБ, сжато: {os.path.getsize(out)/1e6:.2f} МБ")

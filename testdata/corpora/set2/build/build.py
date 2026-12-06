"""Build docs/, edits/ and truth.json from the annotated sources in src/ (standard library only).

Markup:  [[R ref kind flags | text]]  requirement     [[I ref | text]]  author ID
         [[L src rel dst flags | text]] link evidence [[N | text]]      decoy
(written with the characters U+27E6, U+00A6 and U+27E7)
Run: uv run --no-project build.py
"""
import json, os, re, shutil, sys
sys.dont_write_bytecode = True
from edits import EDITS
from covers import COVERS, NOTE

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
TOKEN = re.compile("(⟦[^¦⟦⟧]*¦|⟧)")

def parse(src):
    out, pos, stack, marks = [], 0, [], []
    for t in TOKEN.split(src):
        if t.startswith("⟦"):
            stack.append((t[1:-1].split(), pos))
        elif t == "⟧":
            head, start = stack.pop()
            marks.append((head, start, pos))
        else:
            assert "⟦" not in t and "¦" not in t, t[:80]
            b = t.encode("utf-8")
            out.append(b)
            pos += len(b)
    assert not stack, "unclosed marker"
    return b"".join(out), marks

def headings(data):
    """ATX and setext headings: list of (byte offset, level, text)."""
    found, off, prev, fence = [], 0, None, False
    for line in data.split(b"\n"):
        s = line.decode("utf-8")
        if s.startswith("```"):
            fence = not fence
        m = None if fence else re.match(r"(#{1,6})\s+(.*?)\s*#*\s*$", s)
        if m:
            found.append((off, len(m.group(1)), m.group(2)))
            prev = None
        elif not fence and prev and re.match(r"(=+|-+)\s*$", s):
            found.append((prev[0], 1 if s[0] == "=" else 2, prev[1].strip()))
            prev = None
        else:
            plain = s.strip() and not re.match(r"\s*([|>*+-]|\d+\.)", s)
            prev = (off, s) if plain else None
        off += len(line) + 1
    return found

def section(hs, at):
    stack = []
    for off, level, text in hs:
        if off > at:
            break
        stack = [h for h in stack if h[0] < level] + [(level, text)]
    return [t for _, t in stack]

def span(data, s, e):
    return {"start_line": 1 + data[:s].count(b"\n"), "end_line": 1 + data[:max(e - 1, s)].count(b"\n"),
            "start_byte": s, "end_byte": e, "text": data[s:e].decode("utf-8")}

def truth_of(name, data, marks):
    hs = headings(data)
    ids = {h[1]: (s, e) for h, s, e in marks if h[0] == "I"}
    reqs, links, decoys = [], [], []
    for h, s, e in sorted(marks, key=lambda m: (m[1], m[2])):
        if h[0] == "R":
            r = {"ref": h[1], "kind": h[2], "section": section(hs, s), **span(data, s, e)}
            if len(h) > 3:
                r["flags"] = h[3].split(",")
            if h[1] in ids:
                id_s = span(data, *ids.pop(h[1]))
                r["author_id"], r["id_span"] = id_s["text"], id_s
            reqs.append(r)
        elif h[0] == "L":
            l = {"src": h[1], "rel": h[2], "dst": h[3], **span(data, s, e)}
            if len(h) > 4:
                l["flags"] = h[4].split(",")
            links.append(l)
        elif h[0] == "N":
            decoys.append(span(data, s, e))
        else:
            assert h[0] == "I", h
    assert not ids, (name, "ID without requirement", list(ids))
    d = {"name": name, "covers": COVERS[os.path.basename(name)[:-4]], "requirements": reqs}
    if links:
        d["links"] = links
    if decoys:
        d["not_ids"] = decoys
    return d

def apply(src, op):
    if op[0] == "replace":
        _, old, new = op
        assert src.count(old) == 1, (old, src.count(old))
        return src.replace(old, new)
    if op[0] == "swap":
        _, a, b = op
        assert src.count(a) == 1 and src.count(b) == 1, (a, src.count(a), b, src.count(b))
        return src.replace(a, "\x00").replace(b, a).replace("\x00", b)
    if op[0] == "after":
        _, anchor, text = op
        assert src.count(anchor) == 1, (anchor, src.count(anchor))
        return src.replace(anchor, anchor + text)
    raise ValueError(op[0])

def write(path, data):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as f:
        f.write(data)

def main():
    for d in ("docs", "edits"):
        shutil.rmtree(os.path.join(ROOT, d), ignore_errors=True)
    docs = []
    for fn in sorted(os.listdir(os.path.join(HERE, "src"))):
        if not fn.endswith(".src"):
            continue
        stem = fn[:-4]
        name = f"docs/{stem}.txt"
        src = open(os.path.join(HERE, "src", fn), encoding="utf-8").read()
        data, marks = parse(src)
        write(os.path.join(ROOT, name), data)
        doc = truth_of(name, data, marks)
        base = [r["ref"] for r in doc["requirements"]]
        edits = []
        for kind in ("typo", "reorder", "insert"):
            ops = EDITS.get(stem, {}).get(kind)
            if not ops:
                continue
            s = src
            for op in ops:
                s = apply(s, op)
            edata, emarks = parse(s)
            write(os.path.join(ROOT, "edits", kind, name), edata)
            after = truth_of(name, edata, emarks)
            order = [r["ref"] for r in after["requirements"]]
            e = {"name": kind, "kind": kind, "after": after, "kept": [r for r in order if r in base]}
            added = [r for r in order if r not in base]
            if added:
                e["added"] = added
            edits.append(e)
        if edits:
            doc["edits"] = edits
        docs.append(doc)
    with open(os.path.join(ROOT, "truth.json"), "w", encoding="utf-8") as f:
        json.dump({"note": NOTE, "docs": docs}, f, ensure_ascii=False, indent=1)
        f.write("\n")

main()

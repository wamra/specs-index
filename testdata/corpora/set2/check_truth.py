"""Check truth.json of this corpus against the documents next to it (standard library only).

Run: uv run --no-project check_truth.py [directory]
"""
import json, os, re, sys

KINDS = {"functional", "nonfunctional", "constraint", "business", "story", "acceptance"}
FLAGS = {"compound", "case", "tbd", "tbr", "vague", "escape_clause", "duplicate_id", "reused_id", "dangling_ref"}
RELS = {"parent_of", "implements", "verified_by", "depends_on", "conflicts_with", "references", "traces_to"}
EDIT_KINDS = {"typo", "reorder", "insert"}

errors = []

def err(msg):
    errors.append(msg)

def norm(s):
    return s.strip().lower().replace(" ", "-")

def check_span(where, data, sp):
    s, e = sp["start_byte"], sp["end_byte"]
    if not (0 <= s <= e <= len(data)):
        err(f"{where}: offsets {s}..{e} outside the document ({len(data)} bytes)")
        return
    if data[s:e] != sp["text"].encode("utf-8"):
        err(f"{where}: bytes {s}..{e} are {data[s:e]!r}, label says {sp['text']!r}")
    sl = 1 + data[:s].count(b"\n")
    el = 1 + data[:max(e - 1, s)].count(b"\n")
    if sp["start_line"] != sl:
        err(f"{where}: start_line {sp['start_line']}, document says {sl}")
    if sp["end_line"] != el:
        err(f"{where}: end_line {sp['end_line']}, document says {el}")

def check_doc(label, doc, data):
    """Validate one DocTruth against the bytes of its document."""
    reqs = doc["requirements"]
    refs = [r["ref"] for r in reqs]
    if len(set(refs)) != len(refs):
        err(f"{label}: refs are not unique")
    byref = {r["ref"]: r for r in reqs}
    prev_end = -1
    for r in reqs:
        w = f"{label} {r['ref']}"
        check_span(w, data, r)
        if r["end_byte"] <= r["start_byte"]:
            err(f"{w}: empty span")
        if r["start_byte"] < prev_end:
            err(f"{w}: overlaps or precedes the previous requirement")
        prev_end = r["end_byte"]
        if r.get("kind") not in KINDS:
            err(f"{w}: kind {r.get('kind')!r}")
        for f in r.get("flags", []):
            if f not in FLAGS:
                err(f"{w}: unknown flag {f!r}")
        if not r.get("section"):
            err(f"{w}: empty section path")
        if ("author_id" in r) != ("id_span" in r):
            err(f"{w}: author_id and id_span must come together")
        if "id_span" in r:
            check_span(w + " id_span", data, r["id_span"])
            if r["id_span"]["text"] != r["author_id"]:
                err(f"{w}: id_span text differs from author_id")
            if r["id_span"]["start_byte"] < r["end_byte"] and r["id_span"]["end_byte"] > r["start_byte"]:
                err(f"{w}: id_span overlaps the requirement text")
    ids = {}
    for r in reqs:
        if "author_id" in r:
            ids.setdefault(r["author_id"], []).append(r)
    for i, group in ids.items():
        if len(group) > 1:
            for r in group:
                if not ({"duplicate_id", "reused_id"} & set(r.get("flags", []))):
                    err(f"{label} {r['ref']}: author ID {i!r} used {len(group)} times without a duplicate_id or reused_id flag")
    idnorm = {norm(i) for i in ids}
    for r in reqs:
        if {"duplicate_id", "reused_id"} & set(r.get("flags", [])) and len(ids.get(r.get("author_id"), [])) < 2 and "reused_id" not in r.get("flags", []):
            err(f"{label} {r['ref']}: duplicate_id flag on an ID used once")
    for k, l in enumerate(doc.get("links", [])):
        w = f"{label} link#{k} {l['src']}->{l['dst']}"
        check_span(w, data, l)
        if l["rel"] not in RELS:
            err(f"{w}: relation {l['rel']!r}")
        if l["src"] not in byref:
            err(f"{w}: unknown source")
        if l["dst"].startswith("?"):
            if norm(l["dst"][1:]) in idnorm:
                err(f"{w}: marked unresolved but a requirement has that author ID")
        else:
            if l["dst"] not in byref:
                err(f"{w}: target ref does not exist")
            if l["dst"] == l["src"]:
                err(f"{w}: self link")
            if "dangling_ref" in l.get("flags", []):
                err(f"{w}: dangling_ref on a resolved link")
        for f in l.get("flags", []):
            if f not in FLAGS:
                err(f"{w}: unknown flag {f!r}")
    for k, x in enumerate(doc.get("not_ids", [])):
        w = f"{label} decoy#{k} {x['text']!r}"
        check_span(w, data, x)
        if x["text"] in ids:
            err(f"{w}: the decoy text is also a labelled author ID")
        for r in reqs:
            if "id_span" in r and r["id_span"]["start_byte"] < x["end_byte"] and r["id_span"]["end_byte"] > x["start_byte"]:
                err(f"{w}: overlaps the ID span of {r['ref']}")

def main():
    root = sys.argv[1] if len(sys.argv) > 1 else os.path.dirname(os.path.abspath(__file__))
    truth = json.load(open(os.path.join(root, "truth.json"), encoding="utf-8"))
    nd = nreq = nlink = ndecoy = nedit = 0
    names = set()
    for doc in truth["docs"]:
        name = doc["name"]
        if name in names:
            err(f"{name}: listed twice")
        names.add(name)
        data = open(os.path.join(root, name), "rb").read()
        nd += 1
        nreq += len(doc["requirements"])
        nlink += len(doc.get("links", []))
        ndecoy += len(doc.get("not_ids", []))
        check_doc(name, doc, data)
        base_order = [r["ref"] for r in doc["requirements"]]
        for e in doc.get("edits", []):
            nedit += 1
            w = f"{name} edit {e['name']}"
            if e["kind"] not in EDIT_KINDS:
                err(f"{w}: unknown edit kind {e['kind']!r}")
            ep = os.path.join(root, "edits", e["name"], name)
            if not os.path.exists(ep):
                err(f"{w}: edited document {ep} missing")
                continue
            edata = open(ep, "rb").read()
            if edata == data:
                err(f"{w}: the edit changed nothing")
            after = e["after"]
            if after["name"] != name:
                err(f"{w}: after.name differs")
            check_doc(w + " (after)", after, edata)
            after_order = [r["ref"] for r in after["requirements"]]
            kept, added = e["kept"], e.get("added", [])
            if kept != [r for r in after_order if r in set(base_order)]:
                err(f"{w}: kept {kept} is not the base refs in the order of the edited document")
            if added != [r for r in after_order if r not in set(base_order)]:
                err(f"{w}: added {added} differs from the refs only the edited document has")
            if set(kept) | set(added) != set(after_order):
                err(f"{w}: kept+added do not cover the edited document")
            if e["kind"] in ("typo", "reorder"):
                if added or set(kept) != set(base_order):
                    err(f"{w}: must keep every requirement and add none")
            if e["kind"] == "insert" and (len(added) != 1 or set(kept) != set(base_order)):
                err(f"{w}: an insert must add exactly one requirement and keep all")
            if e["kind"] == "reorder" and after_order == base_order:
                err(f"{w}: the order did not change")
            if e["kind"] == "typo" and after_order != base_order:
                err(f"{w}: a typo edit changed the order")
    listed = {os.path.basename(n) for n in names}
    on_disk = {f for f in os.listdir(os.path.join(root, "docs")) if f.endswith(".txt")}
    if listed != on_disk:
        err(f"documents on disk and in truth differ: {sorted(listed ^ on_disk)}")
    for e in errors:
        print("ERROR", e)
    status = "FAILED" if errors else "OK"
    print(f"check_truth {status}: {nd} documents, {nreq} requirements, {nlink} links, {ndecoy} decoys, {nedit} edit scenarios, {len(errors)} errors")
    sys.exit(1 if errors else 0)

main()

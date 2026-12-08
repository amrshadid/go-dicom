#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Generate codes/gen_cids.go from DICOM PS3.16.

Reads the standard's DocBook source, as published at
https://dicom.nema.org/medical/dicom/current/source/docbook/part16/part16.xml
and writes, for every context group of Annex B, its number, name, keyword,
UID, version and whether it is extensible, and its codes: the Coding Scheme
Designator, Code Value, Coding Scheme Version and Code Meaning of each row,
with the groups a group includes ("Include CID 4030") resolved into it. A
row's SNOMED-RT ID, when the table gives one, is kept beside its code: it is
the Code Value an instance written with the deprecated SRT designator holds.
It also writes the coding schemes of Table 8-1, with the ones whose
description says they are deprecated marked so, the SNOMED CT code of each
Body Part Examined term (Table L-1), and whether each anatomic concept of
Table L-5 is a paired structure.

Codes are written once each, as text with offsets, and a group lists the
codes it holds by index, so the tables stay small in the binary.

    python3 scripts/gen/ps316-cids.py part16.xml | gofmt > codes/gen_cids.go

scripts/gen/standard.sh <edition> runs it with the other generators over one
edition and gofmts the result.

Needs: Python 3, standard library only (run by scripts/gen/standard.sh).
"""
import re
import sys
import xml.etree.ElementTree as ET

D = "{http://docbook.org/ns/docbook}"
INVISIBLE = dict.fromkeys(map(ord, "\u200b\u200c\u200d\u2060\ufeff"))


def text(e):
    return " ".join("".join(e.itertext()).translate(INVISIBLE).split()) if e is not None else ""


def q(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


root = ET.parse(sys.argv[1]).getroot()
m = re.search(r"(\d{4}[a-z])", text(root.find(D + "subtitle")))
edition = m.group(1) if m else ""
if not edition:
    sys.exit("PS3.16: no edition in the document's subtitle")

# ------------------------------------------------------------ Table 8-1

schemes = []  # (designator, uid, name, deprecated)
for t in root.iter(D + "table"):
    if t.get("label") != "8-1":
        continue
    for tr in t.find(D + "tbody"):
        tds = tr.findall(D + "td")
        if len(tds) < 3:
            continue
        designator = text(tds[0])
        if not designator:
            continue
        desc = text(tds[-1])
        schemes.append((designator, text(tds[1]).replace(" ", ""), text(tds[2]),
                        "This Coding Scheme is deprecated" in desc))
scheme_index = {s[0]: i for i, s in enumerate(schemes)}
listed_count = len(schemes)

# ------------------------------------------------------------- Annex B


def field(sec, name):
    for vle in sec.iter(D + "varlistentry"):
        if text(vle.find(D + "term")) == name + ":":
            return text(vle.find(D + "listitem"))
    return ""


groups = {}  # number -> dict
for sec in root.iter(D + "section"):
    m = re.fullmatch(r"CID (\d+)", sec.get("label") or "")
    if not m:
        continue
    n = int(m.group(1))
    rows, includes = [], []
    for t in sec.findall(D + "table"):
        heads = [text(x) for x in t.iter(D + "th")]
        if "Code Value" not in heads or "Coding Scheme Designator" not in heads:
            continue
        col = {h: i for i, h in enumerate(heads)}
        body = t.find(D + "tbody")
        for tr in body if body is not None else []:
            tds = tr.findall(D + "td")
            said = text(tr)
            if len(tds) == 1 or said.startswith("Include"):
                for x in tr.iter(D + "xref"):
                    mm = re.match(r"sect_CID_(\d+)$", x.get("linkend") or "")
                    if mm:
                        includes.append(int(mm.group(1)))
                continue
            if len(tds) < len(heads):
                continue

            def cell(h):
                return text(tds[col[h]]) if h in col else ""
            rows.append((cell("Coding Scheme Designator"), cell("Code Value"), cell("Coding Scheme Version"),
                         cell("Code Meaning"), cell("SNOMED-RT ID")))
    groups[n] = {
        "name": text(sec.find(D + "title")),
        "keyword": field(sec, "Keyword"),
        "uid": field(sec, "UID"),
        "version": field(sec, "Version"),
        # A group of no Type (a retired one, or a dynamic one such as CID 82)
        # is taken as extensible: it does not list every code allowed.
        "extensible": field(sec, "Type").lower() != "non-extensible",
        "rows": rows,
        "includes": includes,
    }


def resolve(n, seen):
    """The rows of a group with the groups it includes, in order, each code
    once."""
    if n in seen or n not in groups:
        return []
    seen = seen | {n}
    out = list(groups[n]["rows"])
    for i in groups[n]["includes"]:
        out += resolve(i, seen)
    return out


codes = {}  # row -> index
code_list = []
members = {}
for n in sorted(groups):
    idx, keys = [], set()
    for r in resolve(n, frozenset()):
        if (r[0], r[1]) in keys:
            continue
        keys.add((r[0], r[1]))
        if r not in codes:
            codes[r] = len(code_list)
            code_list.append(r)
        idx.append(codes[r])
    members[n] = idx
if len(code_list) >= 1 << 16:
    sys.exit(f"{len(code_list)} codes do not fit the uint16 indexes")

for r in code_list:
    if r[0] and r[0] not in scheme_index:
        scheme_index[r[0]] = len(schemes)
        schemes.append((r[0], "", "", False))  # used by a group, not in Table 8-1
if len(schemes) >= 1 << 8:
    sys.exit(f"{len(schemes)} coding schemes do not fit the uint8 indexes")

# ---------------------------------------------------------------- output

out = [f"""// Code generated by scripts/gen/ps316-cids.py from DICOM PS3.16 {edition}
// Annex B and Table 8-1 (the DocBook XML NEMA publishes). DO NOT EDIT.
// DICOM edition: {edition}

package codes

// standardEdition is the edition of PS3.16 the tables are generated from.
const standardEdition = {q(edition)}

// schemes are the coding schemes of PS3.16 Table 8-1, and after them the
// designators the context groups use that the table does not list: {len(schemes)}
// designators.
var schemes = [...]CodingScheme{{"""]
for i, (d, u, name, dep) in enumerate(schemes):
    listed = "true" if i < listed_count else "false"
    out.append(f"\t{{Designator: {q(d)}, UID: {q(u)}, Name: {q(name)}, Deprecated: {'true' if dep else 'false'}, "
               f"Listed: {listed}}},")
out.append("}\n")

# Each code's fields, joined by NUL: value, version, meaning, SNOMED-RT ID.
text_parts, offsets, pos = [], [], 0
for s, v, ver, mean, rt in code_list:
    piece = "\x00".join((v, ver, mean, rt)) + "\x00"
    offsets.append((scheme_index.get(s, 0) if s else 255, pos))
    text_parts.append(piece)
    pos += len(piece.encode())
blob = "".join(text_parts)
out.append(f"// codeText holds the fields of the {len(code_list)} codes of the context groups, each")
out.append("// Code Value, Coding Scheme Version, Code Meaning and SNOMED-RT ID followed")
out.append("// by a NUL.")
out.append("const codeText = \"\" +")
lines = []
chunk = ""
for ch in blob:
    chunk += ch
    if len(chunk) >= 100 and ch == "\x00":
        lines.append(chunk)
        chunk = ""
if chunk:
    lines.append(chunk)


def golit(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"').replace("\x00", "\\x00") + '"'


out.append(" +\n".join("\t" + golit(l) for l in lines))
out.append("")
out.append("// codeIndex is, for each code, its scheme (an index into schemes) and where its")
out.append("// fields start in codeText.")
out.append("var codeIndex = [...]codeEntry{")
row = []
for s, p in offsets:
    row.append(f"{{{s}, {p}}}")
    if len(row) == 8:
        out.append("\t" + ", ".join(row) + ",")
        row = []
if row:
    out.append("\t" + ", ".join(row) + ",")
out.append("}\n")

out.append(f"// groups are the {len(groups)} context groups of PS3.16 Annex B, by number. Codes")
out.append("// are the group's codes, with those of the groups it includes, as a range of")
out.append("// groupCodes.")
out.append("var groups = [...]groupEntry{")
flat, start = [], 0
for n in sorted(groups):
    g = groups[n]
    out.append(f"\t{{Number: {n}, Name: {q(g['name'])}, Keyword: {q(g['keyword'])}, UID: {q(g['uid'])}, "
               f"Version: {q(g['version'])}, Extensible: {'true' if g['extensible'] else 'false'}, "
               f"first: {start}, count: {len(members[n])}}},")
    flat += members[n]
    start += len(members[n])
out.append("}\n")
out.append("// groupCodes are the codes of each group, as indexes into codeIndex.")
out.append("var groupCodes = [...]uint16{")
for i in range(0, len(flat), 16):
    out.append("\t" + ", ".join(str(x) for x in flat[i:i + 16]) + ",")
out.append("}\n")

# ------------------------------------------------------------- Annex L
#
# Table L-1 gives each Body Part Examined term its SNOMED CT code, and Table
# L-5 says of each anatomic concept whether it is a paired structure.


def table_rows(label):
    for t in root.iter(D + "table"):
        if t.get("label") == label:
            return [[text(c) for c in tr.findall(D + "td")] for tr in t.find(D + "tbody")]
    sys.exit(f"PS3.16 has no Table {label}")


body_parts = sorted({(r[3], r[1], r[2]) for r in table_rows("L-1") if len(r) > 3 and r[0] == "SCT" and r[3]})
if len({term for term, _, _ in body_parts}) != len(body_parts):
    sys.exit("Table L-1 names a Body Part Examined term twice")
# A code the table lists twice with different answers (51114001 is Artery,
# paired, and Endo-arterial, not) is left out: it is not known.
said = {}
for r in table_rows("L-5"):
    if len(r) > 2 and r[2] in ("Y", "N"):
        said.setdefault(r[0], set()).add(r[2] == "Y")
paired = sorted((code, answers.pop()) for code, answers in said.items() if len(answers) == 1)
out.append(f"// bodyPartCodes is the SNOMED CT Code Value and Code Meaning of each Body")
out.append(f"// Part Examined term (PS3.16 Table L-1): {len(body_parts)} terms.")
out.append("var bodyPartCodes = map[string][2]string{")
for term, code, meaning in body_parts:
    out.append(f"\t{q(term)}: {{{q(code)}, {q(meaning)}}},")
out.append("}\n")
out.append(f"// pairedStructures says of each SNOMED CT Code Value of an anatomic concept")
out.append(f"// whether it is a paired structure (PS3.16 Table L-5): {len(paired)} concepts.")
out.append("var pairedStructures = map[string]bool{")
for code, yes in paired:
    out.append(f"\t{q(code)}: {'true' if yes else 'false'},")
out.append("}")
print("\n".join(out))
print(f"PS3.16 {edition}: {len(groups)} context groups, {len(code_list)} codes, {len(flat)} memberships, "
      f"{len(schemes)} coding schemes, {len(body_parts)} body parts, {len(paired)} concepts paired or not",
      file=sys.stderr)

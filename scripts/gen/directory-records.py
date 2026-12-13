#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Generate fileset/gen_record_types.go from PS3.3 Annex F and A and PS3.4.

Each directory record definition of PS3.3 F.5 says which instances it
references, in two sentences of its first paragraph:

    The description of these Keys may be found in the Modules related to the
    <IE> IE of <IODs>. This Directory Record shall be used to reference ...

<IODs> is either a reference to one or more IOD sections ("the RT Dose IOD",
"the Surface Scan Mesh IOD and the Surface Scan Point Cloud IOD", "the RT
Second Generation IODs") or a plural naming a kind ("Image IODs", "Waveform
IODs"). The second sentence may add a Modality ("having a Modality
(0008,0060) of "PLAN""). PS3.3 Annex A gives each IOD its Information
Entities, the first column of its module table, and, in its constraints, the
Value its Modality "shall be". PS3.4 Tables B.5-1 and GG.3-1 give each Storage
SOP Class its IOD. This reads the standard's DocBook source, as published at

    https://dicom.nema.org/medical/dicom/2026d/source/docbook/part03/part03.xml
    https://dicom.nema.org/medical/dicom/2026d/source/docbook/part04/part04.xml

and gives each Storage SOP Class the record type whose definition references
its IOD. A definition that names IODs, or a Modality, is more particular
than one that names a kind by its IE, and wins over it: a Key Object
Selection Document is a KEY OBJECT DOC and not an SR DOCUMENT, an RT Beams
Delivery Instruction (Modality PLAN) a PLAN and not an RT PLAN. A class that
two definitions of the same weight claim stops the run, as does a definition
whose sentences are in a form this does not read, so an edition that words
them differently is noticed rather than skipped. A class no definition
references is written with no record type; the fileset package says what it
does with one.

Table F.4-1 gives the record types of the root directory entity, and the Note
beneath it the record types retired with the classes they indexed.

Each F.5 definition's table (Tables F.5-1 to F.5-49) gives its record type's
keys. Those of Type 1, 1C, 2 and 2C at the top level of the table are
written out, with those of the macros its top-level Include rows name
(Table 10-12, Content Identification; Table C.38.2-1, Scope of Inventory),
read the same way. A row of a form this does not read stops the run.

    python3 scripts/gen/directory-records.py part03.xml part04.xml | gofmt > fileset/gen_record_types.go

scripts/gen/standard.sh <edition> runs it with the other generators over one edition.

Needs: Python 3, standard library only (run by scripts/gen/standard.sh).
"""
import re
import sys
import xml.etree.ElementTree as ET

DB = "{http://docbook.org/ns/docbook}"
XML_ID = "{http://www.w3.org/XML/1998/namespace}id"
INVISIBLE = dict.fromkeys(map(ord, "​‌‍⁠﻿"))


def text(e):
    return " ".join("".join(e.itertext()).translate(INVISIBLE).split()) if e is not None else ""


def edition_of(root):
    return re.search(r"(\d{4}[a-z])", text(root.find(DB + "subtitle"))).group(1)


def section_number(sid):
    return sid[len("sect_"):] if sid.startswith("sect_") else sid


def within(section, ref):
    """Whether IOD section A.86.1.3 is ref A.86.1 or below it."""
    return section == ref or section.startswith(ref + ".")


def iod_facts(ids3):
    """Each IOD module table of Annex A: its section, its IEs, and the
    Modality its constraints say it shall be."""
    iods = {}
    for sid, sec in ids3.items():
        if not sid.startswith("sect_A.") or sec.tag != DB + "section":
            continue
        title = text(sec.find(DB + "title"))
        if not title.endswith("IOD Module Table") and not title.endswith("IOD Modules"):
            continue
        table = sec.find(".//" + DB + "table")
        if table is None:
            continue
        ies = []
        rows = [tr.findall(DB + "td") for tr in table.find(DB + "tbody")]
        width = max((len(tds) for tds in rows), default=0)
        for tds in rows:
            # A row that begins an IE has one cell more than the rows its
            # rowspan covers; that first cell is the IE.
            if tds and len(tds) == width:
                ie = text(tds[0])
                if ie and ie not in ies:
                    ies.append(ie)
        # The IOD is the parent section of its module table: A.18 for
        # A.18.3.
        number = section_number(sid)
        iod = number.rsplit(".", 1)[0]
        parent = ids3.get("sect_" + iod)
        modality = ""
        if parent is not None:
            m = re.search(r"[Mm]odality \(0008,0060\) shall be ([A-Z][A-Z0-9_]*)", text(parent))
            if m:
                modality = m.group(1)
        iods[iod] = {"ies": ies, "modality": modality, "title": text(parent.find(DB + "title")) if parent is not None else ""}
    return iods


def record_definitions(ids3):
    """Each F.5 record definition: its type, the IE and IOD sections it
    references, and the Modality it asks for."""
    defs = []
    n = 1
    while "sect_F.5.%d" % n in ids3:
        sec = ids3["sect_F.5.%d" % n]
        n += 1
        title = text(sec.find(DB + "title"))
        if "(Retired)" in title:
            continue
        body = " ".join(text(p) for p in sec.findall(DB + "para"))
        rtype = re.search(r'Directory Record Type \(0004,1430\) of Value "([A-Z ]+)"', body)
        assert rtype, (title, body[:200])
        rtype = rtype.group(1)
        if rtype in ("PATIENT", "STUDY", "SERIES"):
            continue
        para = None
        for p in sec.findall(DB + "para"):
            if "Modules related to" in text(p) or "found in the" in text(p):
                para = p
                break
        assert para is not None, (rtype, body[:300])
        raw = ET.tostring(para, encoding="unicode")
        about = re.search(r"found in (?:.*?Modules related to )?the (.+?) IEs? of (.*?)\.\s", text(para) + " ")
        assert about, (rtype, text(para))
        ie = about.group(1)
        # The IOD sections named in the sentence about the keys, and in the
        # one that says what the record references.
        refs = []
        head = raw.split("shall be used to reference")[0]
        refs += re.findall(r'linkend="(sect_A\.[0-9.]+)"', head)
        tail = raw.split("shall be used to reference")[1] if "shall be used to reference" in raw else ""
        tail = tail.split("Lower-Level Directory Entity")[0]
        refs += re.findall(r'linkend="(sect_A\.[0-9.]+)"', tail)
        refs = sorted({section_number(r) for r in refs})
        modality = re.search(r'having a Modality \(0008,0060\) of "([A-Z]+)"', text(para))
        defs.append({"type": rtype, "ie": "Instance-level" if ie.startswith("Instance-level") else ie,
                     "iods": refs, "modality": modality.group(1) if modality else "", "title": title})
    return defs


TAG = re.compile(r"\(([0-9A-F]{4}),([0-9A-F]{4})\)")


def table_keys(ids3, table, seen=()):
    """The top-level Attributes of a key table, with those of the macros its
    top-level Include rows name, as (tag, type, name). Rows inside a
    sequence (">") are not keys of their own: the sequence is copied whole."""
    assert table.get(XML_ID) not in seen, ("an Include loops", table.get(XML_ID))
    seen = seen + (table.get(XML_ID),)
    keys = []
    for tr in table.find(DB + "tbody"):
        tds = tr.findall(DB + "td")
        first = text(tds[0]) if tds else ""
        if first.startswith(">"):
            continue
        if first.startswith("Include"):
            links = [x.get("linkend") for x in tr.iter(DB + "xref") if (x.get("linkend") or "").startswith("table_")]
            assert len(links) == 1, ("an Include row that names no one table", table.get(XML_ID), first)
            keys += table_keys(ids3, ids3[links[0]], seen)
            continue
        if first.startswith("Any ") or len(tds) < 3:
            continue
        m = TAG.fullmatch(text(tds[1]))
        assert m, ("a key row with no tag", table.get(XML_ID), first, text(tds[1]))
        kind = text(tds[2])
        assert kind in ("1", "1C", "2", "2C", "3"), ("a key of no Type", table.get(XML_ID), first, kind)
        if kind != "3":
            keys.append(("0x%s, 0x%s" % (m.group(1), m.group(2)), kind, first))
    return keys


def record_keys(ids3):
    """The keys of each record type that is not retired, from its F.5 table."""
    out = []
    n = 1
    while "sect_F.5.%d" % n in ids3:
        sec = ids3["sect_F.5.%d" % n]
        n += 1
        title = text(sec.find(DB + "title"))
        if "(Retired)" in title:
            continue
        body = " ".join(text(p) for p in sec.findall(DB + "para"))
        rtype = re.search(r'Directory Record Type \(0004,1430\) of Value "([A-Z ]+)"', body).group(1)
        tables = list(sec.iter(DB + "table"))
        assert len(tables) == 1, ("a record definition with %d key tables" % len(tables), title)
        out.append((rtype, tables[0].get(XML_ID), table_keys(ids3, tables[0])))
    return out


def table_f41(ids3):
    table = ids3["table_F.4-1"]
    root = []
    for tr in table.find(DB + "tbody"):
        tds = tr.findall(DB + "td")
        if len(tds) >= 3 and "Root Directory Entity" in text(tds[0]):
            root = [t.strip() for t in text(tds[2]).split(",") if t.strip() and t.strip() != "PRIVATE"]
    assert root, "no root row in Table F.4-1"
    # The record types retired with their classes, in the Note under the table.
    note = ""
    parent = None
    for sec in ids3.values():
        if sec.tag == DB + "section" and table in list(sec.iter(DB + "table")):
            parent = sec
            break
    for n in parent.iter(DB + "note"):
        note += " " + text(n)
    retired = []
    # "Directory Record Types OVERLAY, MODALITY LUT, ... STORED PRINT and
    # MRDR were previously defined."
    for m in re.finditer(r"Directory Record Types? (.+?) (?:was|were) previously defined", note):
        for t in re.split(r",?\s+and\s+|,\s*", m.group(1)):
            t = t.strip()
            assert re.fullmatch(r"[A-Z0-9][A-Z0-9 ]*", t), (t, m.group(0))
            if t not in retired:
                retired.append(t)
    assert retired, "no retired record types in the Note to Table F.4-1"
    return root, retired, note


def main():
    r3 = ET.parse(sys.argv[1]).getroot()
    r4 = ET.parse(sys.argv[2]).getroot()
    edition = edition_of(r3)
    assert edition == edition_of(r4), "part03 and part04 are of different editions"
    ids3 = {e.get(XML_ID): e for e in r3.iter() if e.get(XML_ID)}
    ids4 = {e.get(XML_ID): e for e in r4.iter() if e.get(XML_ID)}

    # The Storage SOP Classes and their IODs: Table B.5-1, and Table GG.3-1
    # for the classes whose instances have no Patient (Hanging Protocol, Color
    # Palette, the implant templates, the protocols, Inventory).
    classes = []  # (uid, name, IOD section)
    for table in ("table_B.5-1", "table_GG.3-1"):
        n = len(classes)
        for tr in ids4[table].find(DB + "tbody"):
            tds = tr.findall(DB + "td")
            if len(tds) < 3:
                continue
            olink = tds[2].find(".//" + DB + "olink")
            if olink is None or not (olink.get("targetptr") or "").startswith("sect_A."):
                continue
            classes.append((text(tds[1]), text(tds[0]), section_number(olink.get("targetptr"))))
        assert len(classes) > n, "no SOP Classes in " + table

    iods = iod_facts(ids3)
    defs = record_definitions(ids3)
    root, retired, note = table_f41(ids3)

    rows = []
    unreferenced = []
    for uid, name, iod in classes:
        facts = iods.get(iod)
        best, weight = [], -1
        for d in defs:
            if d["modality"]:
                # "Plan SOP Instances having a Modality (0008,0060) of
                # "PLAN", such as the <IOD> or the <IOD>": the IODs are
                # examples, the Modality is the rule.
                if facts is None or facts["modality"] != d["modality"]:
                    continue
                w = 4
            elif iod in d["iods"]:
                w = 3  # the definition names this IOD
            elif d["iods"]:
                # The definition names a section of IODs this one is in
                # (F.5.46: the RT Second Generation IODs of A.86.1). It
                # yields to a definition by the IOD's own IE, so an Enhanced
                # RT Image, an Image IOD of A.86.1, is an IMAGE.
                if not any(within(iod, r) for r in d["iods"]):
                    continue
                w = 1
            else:
                if facts is None or d["ie"] not in facts["ies"]:
                    continue
                w = 2
            if w > weight:
                best, weight = [d["type"]], w
            elif w == weight and d["type"] not in best:
                best.append(d["type"])
        if len(best) > 1:
            sys.exit(f"{uid} {name} (IOD {iod}) is claimed by {best} alike")
        if not best:
            unreferenced.append((uid, name, iod))
            rows.append((uid, name, ""))
            continue
        rows.append((uid, name, best[0]))

    out = sys.stdout
    out.write("// Code generated by scripts/gen/directory-records.py from DICOM PS3.3 %s and PS3.4 %s\n" % (edition, edition))
    out.write("// (the DocBook XML NEMA publishes). DO NOT EDIT.\n")
    out.write("// DICOM edition: %s\n\n" % edition)
    out.write("package fileset\n\n")
    out.write('import "github.com/amrshadid/go-dicom/tag"\n\n')
    out.write("// generatedRecordTypes gives each Storage SOP Class of PS3.4 Tables B.5-1 and\n")
    out.write("// GG.3-1 the Directory Record Type whose PS3.3 F.5 definition references its\n")
    out.write("// IOD, or \"\" when none does. %d classes.\n" % len(rows))
    out.write("var generatedRecordTypes = map[string]string{\n")
    for uid, name, rtype in sorted(rows, key=lambda r: [int(x) for x in r[0].split(".")]):
        out.write('\t"%s": "%s", // %s\n' % (uid, rtype, name))
    out.write("}\n\n")
    out.write("// generatedRootRecordTypes are the record types PS3.3 Table F.4-1 places in the\n")
    out.write("// root directory entity, PRIVATE aside.\n")
    out.write("var generatedRootRecordTypes = []string{%s}\n\n" % ", ".join('"%s"' % t for t in root))
    out.write("// generatedRetiredRecordTypes are the record types the Note to PS3.3 Table F.4-1\n")
    out.write("// says were retired.\n")
    out.write("var generatedRetiredRecordTypes = []string{%s}\n\n" % ", ".join('"%s"' % t for t in retired))
    out.write("// generatedRecordKeys are the keys of each record type's table in PS3.3 F.5\n")
    out.write("// of Type 1, 1C, 2 and 2C, with those of the macros the table includes. The\n")
    out.write("// Attributes within a sequence are not listed: the sequence is copied whole.\n")
    out.write("var generatedRecordKeys = map[string][]recordKey{\n")
    for rtype, table, keys in record_keys(ids3):
        out.write('\t"%s": { // %s\n' % (rtype, table.replace("table_", "Table ")))
        for t, kind, name in keys:
            out.write('\t\t{tag.New(%s), "%s"}, // %s\n' % (t, kind, name))
        out.write("\t},\n")
    out.write("}\n")
    for uid, name, iod in unreferenced:
        print("no record type references %s %s (IOD %s)" % (uid, name, iod), file=sys.stderr)
    print("%d classes, %d with no record type; %d definitions; retired %s" % (len(rows), len(unreferenced), len(defs), retired), file=sys.stderr)


if __name__ == "__main__":
    main()

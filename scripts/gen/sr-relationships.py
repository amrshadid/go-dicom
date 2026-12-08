#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Generate sr/gen_relationships.go from PS3.3 Annex A.35 and PS3.4 Table B.5-1.

Every Structured Report IOD of PS3.3 A.35 has a table "Relationship Content
Constraints for ... IOD" saying which value types may be the source and the
target of which relationship, and a sentence saying whether a relationship may
be by-reference. PS3.4 Table B.5-1 names the Storage SOP class of each IOD.
This reads the standard's DocBook source, as published at

    https://dicom.nema.org/medical/dicom/2026d/source/docbook/part03/part03.xml
    https://dicom.nema.org/medical/dicom/2026d/source/docbook/part04/part04.xml

and writes one entry per SOP class of those IODs. "any type" in a source is
every value type the standard names, "(except CONTAINER)" leaves that one out,
and "any type other than CONTAINS" in the relationship column is the other
relationship types. A cell in a form this does not know stops the run.

    python3 scripts/gen/sr-relationships.py part03.xml part04.xml part06.xml | gofmt > sr/gen_relationships.go

scripts/gen/standard.sh <edition> runs it with the other generators over one edition.

Needs: Python 3, standard library only (run by scripts/gen/standard.sh).
"""
import re
import sys
import xml.etree.ElementTree as ET

DB = "{http://docbook.org/ns/docbook}"
XML_ID = "{http://www.w3.org/XML/1998/namespace}id"

# PS3.3 Table C.17.3-7 and the value types the IOD tables add to it.
VALUE_TYPES = ["TEXT", "CODE", "NUM", "DATETIME", "DATE", "TIME", "UIDREF", "PNAME", "SCOORD", "SCOORD3D",
               "TCOORD", "COMPOSITE", "IMAGE", "WAVEFORM", "CONTAINER", "TABLE"]
# PS3.3 Table C.17.3-8.
RELATIONSHIPS = ["CONTAINS", "HAS OBS CONTEXT", "HAS CONCEPT MOD", "HAS PROPERTIES", "HAS ACQ CONTEXT",
                 "INFERRED FROM", "SELECTED FROM"]


def text(e):
    # The standard puts zero width spaces after the dots of a UID; drop them.
    raw = "".join(e.itertext()).replace("​", "")
    return " ".join(raw.split())


def edition_of(root):
    return re.search(r"(\d{4}[a-z])", text(root.find(DB + "subtitle"))).group(1)


def types(cell, what):
    cell = re.sub(r"\s*\(see below\)", "", cell).strip()
    if cell == "any type":
        return list(VALUE_TYPES)
    if cell == "any type (except CONTAINER)":
        return [t for t in VALUE_TYPES if t != "CONTAINER"]
    out = [c.strip() for c in cell.split(",")]
    for c in out:
        assert c in VALUE_TYPES, (what, cell, c)
    return out


def relationships(cell):
    if cell == "any type other than CONTAINS":
        return [r for r in RELATIONSHIPS if r != "CONTAINS"]
    assert cell in RELATIONSHIPS, cell
    return [cell]


def quoted(items):
    return "[]string{" + ", ".join('"%s"' % i for i in items) + "}"


# SOP classes of an SR IOD that PS3.4 Table B.5-1 does not list. PS3.3 A.35.21
# (Rendition Selection Document IOD) has a table of its own, and its SOP class is
# the DICOM-RTV one of PS3.6 Table A-1, found there by name.
OUTSIDE_B51 = {"Rendition Selection Document Real-Time Communication": 21}


def main():
    r3 = ET.parse(sys.argv[1]).getroot()
    r4 = ET.parse(sys.argv[2]).getroot()
    r6 = ET.parse(sys.argv[3]).getroot()
    edition = edition_of(r3)
    assert edition == edition_of(r4), "part03 and part04 are of different editions"
    ids3 = {e.get(XML_ID): e for e in r3.iter() if e.get(XML_ID)}
    ids4 = {e.get(XML_ID): e for e in r4.iter() if e.get(XML_ID)}

    classes = []  # (uid, name, section number) of the SR IODs of A.35
    for tr in ids4["table_B.5-1"].find(DB + "tbody"):
        tds = tr.findall(DB + "td")
        if len(tds) < 3:
            continue
        olink = tds[2].find(".//" + DB + "olink")
        target = (olink.get("targetptr") or "") if olink is not None else ""
        m = re.fullmatch(r"sect_A\.35\.(\d+)", target)
        if m:
            classes.append((text(tds[1]), text(tds[0]), int(m.group(1))))

    # PS3.6 Table A-1: the UID of each name, to find the classes outside B.5-1.
    uids6 = {}
    for tr in r6.iter(DB + "tr"):
        tds = tr.findall(DB + "td")
        if len(tds) >= 4:
            uids6[text(tds[1])] = text(tds[0])
    for name, n in OUTSIDE_B51.items():
        assert name in uids6, ("PS3.6 has no SOP class named " + name)
        classes.append((uids6[name], name, n))

    rows = []
    for uid, name, n in classes:
        table = ids3.get("table_A.35.%d-2" % n)
        sect = ids3["sect_A.35.%d" % n]
        assert table is not None, ("no relationship table for A.35.%d" % n)
        caption = text(table.find(DB + "caption"))
        assert caption.startswith("Relationship Content Constraints for "), caption
        rules = []
        for tr in table.find(DB + "tbody"):
            tds = [text(td) for td in tr.findall(DB + "td")]
            if len(tds) != 3:
                continue
            rules.append((types(tds[0], name), relationships(tds[1]), types(tds[2], name)))
        assert rules, name
        body = text(sect)
        by_value = "Relationships by-reference are forbidden" in body
        # The Enumerated Values of the value types of the IOD; an IOD that
        # states none (the Extensible SR) takes any.
        m = re.search(r"Enumerated Values: ((?:[A-Z0-9]+,? )+)", body)
        value_types = m.group(1).replace(",", "").split() if m else []
        for v in value_types:
            assert v in VALUE_TYPES, (name, v)
        rows.append((uid, name, "A.35.%d" % n, by_value, value_types, rules))

    out = [f"""// Code generated by scripts/gen/sr-relationships.py from DICOM PS3.3 {edition}
// Annex A.35 and PS3.4 {edition} Table B.5-1. DO NOT EDIT.
// DICOM edition: {edition}

package sr

// relationshipRules are the Relationship Content Constraints of each SR IOD, by
// SOP class: {len(rows)} classes. A rule says which value types may be the
// source of a relationship and which the target. ByValueOnly is true for an IOD
// that forbids a relationship by-reference (Referenced Content Item
// Identifier), and ValueTypes the Enumerated Values of the value types of the
// IOD (nil for one that states none).
var relationshipRules = map[string]srIODRules{{"""]
    for uid, name, sect, by_value, value_types, rules in rows:
        vt = quoted(value_types) if value_types else "nil"
        out.append(f'\t"{uid}": {{Name: "{name}", Section: "{sect}", ByValueOnly: {"true" if by_value else "false"}, ValueTypes: {vt}, Rules: []relationshipRule{{')
        for sources, rels, targets in rules:
            for rel in rels:
                out.append(f'\t\t{{Sources: {quoted(sources)}, Relationship: "{rel}", Targets: {quoted(targets)}}},')
        out.append("\t}},")
    out.append("}")
    print("\n".join(out))


main()

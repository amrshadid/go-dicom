#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Generate validate/tables.go from DICOM PS3.3 and PS3.4.

What an instance of each SOP class must hold is in PS3.3: Annex A gives each
IOD its modules, with usage M, C or U, and Annex C each module its
attributes, with Type 1, 1C, 2, 2C or 3, nesting into sequences with ">" and
including macros by reference. PS3.4 Table B.5-1 names the IOD of each
Storage SOP class. This reads the standard's DocBook XML, as published at

    https://dicom.nema.org/medical/dicom/current/source/docbook/part03/part03.xml
    https://dicom.nema.org/medical/dicom/current/source/docbook/part04/part04.xml

and writes the tables as Go data. Nothing in them is typed by hand.

    python3 scripts/gen/iod-tables.py part03.xml part04.xml | gofmt > validate/tables.go

scripts/gen/standard.sh <edition> runs it with the other generators over one edition
and gofmts the result.

Only what the tables state is taken. A condition is kept as text, and is also
written as data when PS3.3 states it in one of a few sentence forms that name
one attribute by its tag ("Required if Pixel Data Provider URL (0028,7FE0) is
not present", "... is present", "... has a Value of YES", "Image Type
(0008,0008) Value 1 is ORIGINAL or MIXED", "... is present and has a Value of
X"), or in several of them joined by "and", followed by nothing but "May be
present otherwise." when it is followed at all. Wordings that say the same
are read as the form they say ("Shall be present if", "Required when",
"Value 3 of Image Type (0008,0008)", "is set to", "is non-zero length",
"contains Coded Entry Value"), and the form PS3.3 gives a control point
("Required for Control Point 0 of ... or if Gantry Angle changes during beam
administration"). A condition's cross-references (the module, section or
table it names) are written as the published text prints them. A condition on the attribute's own value is prose. A condition that matches a form only in part, that another sentence
about presence qualifies, or whose attribute's name and tag disagree with the
tables, is prose, kept as text for the checker to report as not checked. The
numbers of each are printed on standard error. Enumerated Values and Defined
Terms are taken from a variablelist titled exactly so, in the attribute's
description or in the section its description names "for specialization"
when that section is about the attribute alone; a list that is ambiguous (two
for one value) is left out.

An enhanced multi-frame IOD's Functional Group Macros table is read too: each
macro with its table, its usage and condition, and where it may be ("May not
be used as a Shared Functional Group"), when the usage says.

The context group PS3.3 names beside the Code Sequence Macro a code sequence
includes ("DCID 4031", "BCID 7030") is kept on the sequence's row, with whether
it is defined (D) or a baseline (B); a defined group the macro invocation may
replace is kept as a baseline.

Needs: Python 3, standard library only (run by scripts/gen/standard.sh).
"""
import re
import sys
import xml.etree.ElementTree as ET

D = "{http://docbook.org/ns/docbook}"
XID = "{http://www.w3.org/XML/1998/namespace}id"


# The standard's XML puts zero-width spaces and joiners into some names (the
# camera and GPS attributes of group 0016), where a browser may break a line.
# They are not part of a name, and nobody can see them in a message.
INVISIBLE = dict.fromkeys(map(ord, "\u200b\u200c\u200d\u2060\ufeff"))


def text(e):
    return " ".join("".join(e.itertext()).translate(INVISIBLE).split()) if e is not None else ""


def load(path):
    root = ET.parse(path).getroot()
    ids = {e.get(XID): e for e in root.iter() if e.get(XID)}
    edition = re.search(r"(\d{4}[a-z])", text(root.find(D + "subtitle")))
    return root, ids, edition.group(1) if edition else ""


part3, ids3, edition3 = load(sys.argv[1])
part4, ids4, edition4 = load(sys.argv[2])
if not edition3 or edition3 != edition4:
    sys.exit(f"PS3.3 is edition {edition3!r} and PS3.4 {edition4!r}: give both of one edition")

# Parent of every element, for finding the section a table sits in.
parent = {c: p for p in part3.iter() for c in p}


def section_of(e):
    while e is not None and e.tag != D + "section":
        e = parent.get(e)
    return e


def label_of(e):
    """A section's number, from its id: sect_C.7.1.1 is C.7.1.1."""
    i = e.get(XID) or ""
    return i.split("_", 1)[1] if "_" in i else i


# What a cross-reference to each kind of element reads as, by DocBook's
# gentext for "select: label" ("Section C.7.6.1", "Table C.7-1").
XREF_KIND = {"section": "Section", "table": "Table", "figure": "Figure",
             "equation": "Equation", "chapter": "Chapter"}


def link_text(kind, num, title, doc, style):
    """What a cross-reference reads as in the published text, from its
    target's kind ("section"), number ("C.7.6.1"), title, document ("PS3.4")
    and xrefstyle. "select: title" is the title ("Required if the Display
    Shutter Module is present"), "select: label" the kind and number
    ("Section C.7.6.1"), "select: labelnumber" the number alone, "quotedtitle"
    the title in quotes; "template:" spells it out with %n, %t and %o. A
    title this generator does not have (a part other than PS3.3 and PS3.4) is
    left out, and the label stands for it."""
    if kind == "cid":
        label = f"CID {num}"
    elif kind == "chapter" and num.isalpha():
        label = f"Annex {num}"
    else:
        label = f"{XREF_KIND.get(kind, 'Section')} {num}"
    style = style or "select: label"
    if style.startswith("template:"):
        t = style[len("template:"):]
        if not title:
            t = t.replace(" “%t”", "").replace("%t", label)
        return t.replace("%n", num).replace("%t", title).replace("%o", doc)
    out = []
    for word in style.lower().replace("select:", "").split():
        if word == "label":
            out.append(label)
        elif word == "labelnumber":
            out.append(label if kind == "cid" else num)
        elif word in ("title", "name") and title:
            out.append(title)
        elif word == "quotedtitle" and title:
            out.append(f"“{title}”")
        elif word == "docname":
            out.append(doc)
    if not out:
        out.append(label)
    return " ".join(out)


def title_of(e):
    return text(e.find(D + ("caption" if e.tag == D + "table" else "title")))


def xref_text(x):
    """An xref, a reference within PS3.3, as the published text prints it.
    The XML holds an empty element naming its target; dropping it, as text()
    does, leaves "Required if the or is present.". A bibliography entry
    reads as its abbreviation in brackets ("[ISO/IEC 13818-1]")."""
    tgt = ids3.get(x.get("linkend") or "")
    if tgt is None:
        return ""
    kind = tgt.tag[len(D):]
    if kind == "biblioentry":
        abbrev = text(tgt.find(D + "abbrev"))
        return f"[{abbrev}]" if abbrev else ""
    if kind not in XREF_KIND:
        return ""
    return link_text(kind, tgt.get("label") or label_of(tgt), title_of(tgt), "PS3.3", x.get("xrefstyle"))


def olink_text(x):
    """An empty olink, a reference into another part ("Annex L in PS3.16"),
    as the published text prints it. Titles are known for PS3.4 only."""
    doc, ptr = x.get("targetdoc") or "", x.get("targetptr") or ""
    prefix, _, num = ptr.partition("_")
    kind = {"sect": "section", "chapter": "chapter", "table": "table", "figure": "figure"}.get(prefix, "section")
    if num.startswith("CID_"):
        kind, num = "cid", num[len("CID_"):]
    tgt = {"PS3.3": ids3, "PS3.4": ids4}.get(doc, {}).get(ptr)
    title = title_of(tgt) if tgt is not None else ""
    return link_text(kind, num, title, doc, x.get("xrefstyle"))


def prose(e):
    """text(), with each cross-reference written as the published text
    prints it (xref_text, olink_text)."""
    if e is None:
        return ""
    out = []

    def walk(x):
        if x.tag == D + "xref":
            out.append(xref_text(x))
        elif x.tag == D + "olink" and len(x) == 0 and not (x.text or "").strip():
            out.append(olink_text(x))
        else:
            out.append(x.text or "")
            for c in x:
                walk(c)
        out.append(x.tail or "")
    walk(e)
    return " ".join("".join(out).translate(INVISIBLE).split())


def first_table(sec, caption_test):
    for t in sec.iter(D + "table"):
        if caption_test(text(t.find(D + "caption"))):
            return t
    return None


# ---------------------------------------------------------------- PS3.4 B.5-1

sop_classes = []  # (uid, name, iod section id)
for tr in ids4["table_B.5-1"].find(D + "tbody"):
    tds = tr.findall(D + "td")
    if len(tds) < 3:
        continue
    olink = tds[2].find(".//" + D + "olink")
    uid = text(tds[1])
    if olink is None or not re.fullmatch(r"[0-9.]+", uid):
        continue
    sop_classes.append((uid, text(tds[0]), olink.get("targetptr")))

# --------------------------------------------------------------- IOD modules

USAGE = {"M": "Mandatory", "C": "Conditional", "U": "UserOption"}


def iod_table(section_id):
    sec = ids3.get(section_id)
    if sec is None:
        return None, None
    tab = first_table(sec, lambda c: c.endswith("IOD Modules"))
    return sec, tab


def condition_text(s):
    s = re.sub(r"^[CU]\s*-\s*", "", s)
    return s.strip()


iods = {}  # section label -> (name, table label, [(module name, table id, usage, condition)])
functional_groups = {}  # section label -> (table label, [(macro name, table id, usage as written)])
wanted_tables = set()
for uid, name, target in sop_classes:
    sec, tab = iod_table(target)
    if tab is None:
        continue
    label = label_of(sec)
    if label in iods:
        continue
    modules = []
    for tr in tab.find(D + "tbody"):
        tds = tr.findall(D + "td")
        if len(tds) < 3:
            continue
        mod, ref, usage = tds[-3], tds[-2], tds[-1]
        xref = ref.find(".//" + D + "xref")
        if xref is None:
            continue
        msec = ids3.get(xref.get("linkend"))
        if msec is None:
            continue
        mtab = msec if msec.tag == D + "table" else first_table(
            msec, lambda c: "Attributes" in c or "Module" in c)
        if mtab is None:
            continue
        u = prose(usage)
        modules.append((text(mod), mtab.get(XID), USAGE.get(u[:1], "UserOption"),
                        condition_text(u) if u[:1] == "C" else ""))
        wanted_tables.add(mtab.get(XID))
    caption = text(tab.find(D + "caption"))
    iods[label] = (caption[: -len(" IOD Modules")], tab.get("label"), modules)

    # An enhanced multi-frame IOD names, in a second table, the Functional
    # Group Macros its Shared and Per-Frame Functional Groups Sequences hold
    # (PS3.3 A.1.3, C.7.6.16): the macro, the section that defines it, and
    # the usage, which may also say where the macro may be used.
    fgtab = first_table(sec, lambda c: c.endswith("Functional Group Macros"))
    if fgtab is None:
        continue
    groups = []
    for tr in fgtab.find(D + "tbody"):
        tds = tr.findall(D + "td")
        if len(tds) < 3:
            continue
        xref = tds[1].find(".//" + D + "xref")
        msec = ids3.get(xref.get("linkend")) if xref is not None else None
        if msec is None:
            continue
        mtab = msec if msec.tag == D + "table" else first_table(msec, lambda c: "Attributes" in c)
        if mtab is None:
            continue
        groups.append((text(tds[0]), mtab.get(XID), prose(tds[2])))
        wanted_tables.add(mtab.get(XID))
    functional_groups[label] = (fgtab.get("label"), groups)

# ------------------------------------------------------------ attribute rows

TAG = re.compile(r"\(([0-9A-Fa-fxX]{4}),([0-9A-Fa-fxX]{4})\)")
TYPE = re.compile(r"^(1C|2C|1|2|3)\b")
LIST_TITLE = re.compile(r"^(Enumerated Values|Defined Terms)(?: for Value (\d+))?:$")
ITEMS = [
    (re.compile(r"Only a single Item (shall be included|is permitted)", re.I), (1, 1)),
    (re.compile(r"Exactly one Item shall be included", re.I), (1, 1)),
    (re.compile(r"One or more Items (shall|may) be included", re.I), (1, 0)),
    (re.compile(r"Two or more Items shall be included", re.I), (2, 0)),
    (re.compile(r"Zero or more Items (shall|may) be included", re.I), (0, 0)),
    (re.compile(r"Zero or one Items? shall be included", re.I), (0, 1)),
]


def value_lists(container, direct_only=False):
    """{value number: (enumerated?, [terms])} from the variablelists in
    container, or None for a value given two lists."""
    found, seen = {}, set()
    lists = container.iter(D + "variablelist") if not direct_only else [
        v for v in container.iter(D + "variablelist") if section_of(v) is container]
    for vl in lists:
        m = LIST_TITLE.match(text(vl.find(D + "title")))
        if not m:
            continue
        n = int(m.group(2) or 0)
        if n in seen:
            found[n] = None
            continue
        seen.add(n)
        terms = [text(t) for t in vl.iter(D + "term")]
        terms = [t for t in terms if t]
        if terms:
            found[n] = (m.group(1) == "Enumerated Values", terms)
    return {k: v for k, v in found.items() if v is not None}


ADDITIVE = re.compile(r"plus the following|in addition to", re.I)


def extended(container, lists, direct_only):
    """lists, completed when the container says they add to terms specified
    elsewhere ("shall be those specified in C.7.3.1.1.2, plus the
    following"): the terms of the section named are added, and the lists
    become Defined Terms. Empty when that section cannot be read, since half
    a list would refuse values the standard allows."""
    paras = [p for p in container.iter(D + "para")
             if not direct_only or section_of(p) is container]
    additive = [p for p in paras if ADDITIVE.search(text(p))]
    if not additive:
        return lists
    for p in additive:
        for x in p.iter(D + "xref"):
            base = ids3.get(x.get("linkend") or "")
            if base is None or base.tag != D + "section":
                continue
            more = value_lists(base, direct_only=True)
            if not more:
                continue
            merged = {}
            for n in set(lists) | set(more):
                terms = (lists.get(n, (False, []))[1] + more.get(n, (False, []))[1])
                merged[n] = (False, list(dict.fromkeys(terms)))
            return merged
    return {}


def specialization(cell, name):
    """The value lists of the section the description names, when that
    section is about this attribute alone."""
    for x in cell.iter(D + "xref"):
        sec = ids3.get(x.get("linkend") or "")
        if sec is None or sec.tag != D + "section":
            continue
        if text(sec.find(D + "title")).lower() != name.lower():
            continue
        lists = extended(sec, value_lists(sec, direct_only=True), True)
        if lists:
            return lists, label_of(sec)
    return {}, ""


CID_REF = re.compile(r"(?<![A-Za-z])([BD])CID(\d+)")


def rendered(cell):
    """A cell's text with each link to a context group of PS3.16 written as
    CID<number>, as the published text names it ("BCID 4031 ...")."""
    out = []

    def walk(x):
        if x.tag == D + "olink":
            m = re.match(r"sect_CID_(\d+)$", x.get("targetptr") or "")
            out.append(f"CID{m.group(1)}" if m else "")
        else:
            out.append(x.text or "")
            for c in x:
                walk(c)
        out.append(x.tail or "")
    out.append(cell.text or "")
    for c in cell:
        walk(c)
    return " ".join("".join(out).translate(INVISIBLE).split())


def context_group(cell):
    """(number, defined) of the one context group a cell names for a code
    sequence: "DCID 4031" (defined: the codes are of it) or "BCID 4031" (a
    baseline: others may be used). A defined group the macro invocation may
    replace ("unless otherwise defined in the Macro invocation") is taken as
    a baseline. None when the cell names none, or more than one."""
    said = rendered(cell)
    refs = CID_REF.findall(said)
    if len(set(n for _, n in refs)) != 1 or len(re.findall(r"CID\d+", said)) != 1:
        return None
    kind, n = refs[0]
    defined = kind == "D" and "unless otherwise" not in said.lower()
    return int(n), defined


def condition_sentence(desc):
    m = re.search(r"((?:Required|Shall be present),? (?:if|only if|when|for images where|"
                  r"for (?:the )?(?:first Item|first Control Point|Control Point 0))[^.]*(?:\.\d[^.]*)*\.?)", desc)
    if not m:
        return ""
    s = m.group(1)
    if len(s) > 300:
        s = s[:300].rsplit(" ", 1)[0] + " ..."
    return s


def own_paragraphs(cell):
    """The text of a cell's own paragraphs, without its notes and lists,
    which are informative or list values."""
    out = []
    for p in cell.iter(D + "para"):
        a, skip = parent.get(p), False
        while a is not None and a is not cell:
            if a.tag in (D + "note", D + "variablelist", D + "itemizedlist", D + "orderedlist", D + "table"):
                skip = True
                break
            a = parent.get(a)
        if not skip:
            out.append(prose(p))
    return out


tables = {}
context_groups = {}  # (table id, row index) -> (CID number, defined)
type_overrides = set()  # (table id, row index) of rows whose Type overrides another module's
pending = list(wanted_tables)
while pending:
    tid = pending.pop()
    if tid in tables or tid not in ids3:
        continue
    tab = ids3[tid]
    rows = []
    for tr in tab.find(D + "tbody") if tab.find(D + "tbody") is not None else []:
        tds = tr.findall(D + "td")
        if not tds:
            continue
        first = text(tds[0])
        depth = len(first) - len(first.lstrip(">"))
        name = first.lstrip(">").strip()
        if name.startswith("Include"):
            xref = tds[0].find(".//" + D + "xref")
            target = xref.get("linkend") if xref is not None else ""
            tgt = ids3.get(target)
            if tgt is not None and tgt.tag != D + "table":
                t2 = first_table(tgt, lambda c: True)
                target = t2.get(XID) if t2 is not None else ""
            if target:
                # An inclusion that holds only under a condition says so in
                # its own cell ("Include ... if and only if Value Type
                # (0040,A040) is NUM") or in the description beside it. A
                # description naming a context group is not a condition.
                cond = ""
                for said in (name[len("Include"):].strip(), prose(tds[-1]) if len(tds) > 1 else ""):
                    if re.match(r"(Include )?(Required )?(only )?if\b", said, re.I):
                        cond = said
                        break
                rows.append(("include", depth, target, cond[:300]))
                pending.append(target)
                # "Include Code Sequence Macro ... DCID 4031": the context
                # group of the codes of the sequence the inclusion is in,
                # the nearest row above one level up.
                # Only the Code Sequence Macro: another macro included with a
                # context group beside it names the group of one of its own
                # code sequences, which the macro states again.
                macro = ids3.get(target)
                code_macro = macro is not None and "Code Sequence Macro" in text(macro.find(D + "caption"))
                cid = context_group(tds[-1]) if len(tds) > 1 and code_macro else None
                if cid:
                    for k in range(len(rows) - 2, -1, -1):
                        if rows[k][0] == "attr" and rows[k][1] == depth - 1:
                            context_groups[(tid, k)] = cid
                            break
                        if rows[k][1] < depth - 1:
                            break
            continue
        if len(tds) < 4:
            continue
        m = TAG.search(text(tds[1]))
        t = TYPE.match(text(tds[2]))
        if not m or not t:
            continue
        desc = prose(tds[3])
        lists = extended(tds[3], value_lists(tds[3]), False) if value_lists(tds[3]) else {}
        source = ""
        if not lists:
            lists, source = specialization(tds[3], name)
        items = (0, 0, False)
        for rx, (lo, hi) in ITEMS:
            if rx.search(desc):
                items = (lo, hi, True)
                break
        conditional = t.group(1) in ("1C", "2C")
        cond = condition_sentence(desc) if conditional else ""
        rows.append(("attr", depth, m.group(1).upper() + m.group(2).upper(), name, t.group(1),
                     cond, lists, source, items, own_paragraphs(tds[3]) if conditional else None))
        # "This type definition shall override the definition in the General
        # Series Module" (SC Equipment's Modality, PS3.3 C.8.6.1).
        if re.search(r"[Tt]ype definition shall override the definition in the", desc):
            type_overrides.add((tid, len(rows) - 1))
    tables[tid] = (tab.get("label"), text(tab.find(D + "caption")), label_of(section_of(tab)), rows)

# ---------------------------------------------------------------- conditions
#
# A condition is read as data only when the whole of what the description
# says about presence is one sentence of a form below, naming one attribute,
# optionally followed by "May be present otherwise." Anything else, including
# a sentence that matches a form only in part, stays prose: it is kept as
# text and the checker reports it as not checked.

# Names each tag has in the tables generated, for refusing a condition whose
# name and tag do not agree.
names_by_tag = {}
tags_by_name = {}
for _label, _caption, _section, _rows in tables.values():
    for r in _rows:
        if r[0] == "attr":
            names_by_tag.setdefault(r[2], set()).add(r[3].lower())
            if "X" not in r[2]:
                tags_by_name.setdefault(r[3].lower(), set()).add(r[2])

SENTENCE_END = re.compile(r"(?<=\.)\s+(?=[A-Z\"])")
# A sentence other than the condition that says anything about presence
# makes the description prose: it may qualify the condition.
ABOUT_PRESENCE = re.compile(r"\b(required|present|absent|otherwise|included if|shall not be|only if)\b", re.I)
OTHERWISE = "May be present otherwise."
# "Required for Control Point 0 of Control Point Delivery Sequence
# (3008,0040) or if Gantry Angle changes during beam administration." (the
# treatment record's words for the same) is of this form too.
FIRST_ITEM = re.compile(r"Required for (?:the )?(?:first Item of|first Item in|Control Point 0 of|first Control Point of) "
                        r"(?:the )?[A-Z][A-Za-z -]*Sequence"
                        r"(?: \([0-9A-F]{4},[0-9A-F]{4}\))?,? (?:or )?(?:if|when) (?:the )?[A-Za-z0-9 ()-]+?"
                        r"(?: \([0-9A-F]{4},[0-9A-F]{4}\))? "
                        r"(?:changes?|is changed) (?:during|within) (?:the )?(?:Beam|[Ss]etup|Segment|beam administration|beam delivery)\.?")
# "Required for first Item of Control Point Sequence if Number of Range
# Shifters (300A,0312) is non-zero, or if Range Shifter Setting (300A,0362)
# changes during Beam": in the first item when the clause holds, and in a
# later one when it changes.
FIRST_ITEM_IF = re.compile(r"Required for (?:the )?(?:first Item of|first Item in) (?:the )?[A-Z][A-Za-z -]*Sequence"
                           r"(?: \([0-9A-F]{4},[0-9A-F]{4}\))? if (?P<clause>.+?), (?:or|and in subsequent control points) if "
                           r"[A-Za-z0-9 ()-]+?(?: \([0-9A-F]{4},[0-9A-F]{4}\))?"
                           r"(?: or [A-Za-z0-9 ()-]+?(?: \([0-9A-F]{4},[0-9A-F]{4}\))?)? "
                           r"changes? during (?:the )?(?:Beam|beam)\.?")
# What PS3.5 7.4 says of an unsatisfied condition anyway.
DEFAULT = re.compile(r"(?:It )?[Ss]hall not be present otherwise\.?$|Otherwise not used\.?$")
# Allowed under a further condition.
ALLOWED_IF = re.compile(r"(?:Otherwise may be present if|May be present otherwise (?:only )?if|May (?:also )?be present if|"
                        r"May be present for other) ")
# About the values or the items, not about whether the attribute is there.
NOT_PRESENCE = re.compile(r"(?:Only a single (?:Value|Item)|One or more Items|The same number of|Shall have the same number|"
                          r"Shall be consistent|When present,|Once this Attribute|For each point|"
                          r"More than one Value may be present|(?:One|Two) or more Items shall be present|"
                          r"Only one Item shall be present|A single Value shall be present|Zero or one Items? shall be included)")
# The first sentence of an attribute's description says what the attribute
# is ("Sequence of blocks recorded as being present during beam delivery"),
# not whether it is there, unless it begins as a sentence about presence
# does.
PRESENCE_START = re.compile(r"(?:Required|Shall|May|Must|Only|If|Not|Absent|Present|Otherwise|When|Unless|Mutually)\b", re.I)
# A term may be followed by what it means: "A (Anterior)", "DF (Digitized Film)".
VALUE = r'(?:"[^"]+"(?: \([A-Za-z0-9 -]+\))?|[A-Z0-9][A-Z0-9_]*(?: [A-Z0-9][A-Z0-9_]*)*(?: \([A-Z][A-Za-z -]*\))?)'
VALUES = rf"(?:either )?(?P<values>{VALUE}(?:, {VALUE})*(?:,? or {VALUE})*)"
# "is not A and not B": none of them.
NOT_VALUES = rf"(?P<values>{VALUE}(?:,? (?:and not|or|nor) {VALUE}|, {VALUE})*)"
SUBJECT = r"(?:the Value of |the value of |the )?(?P<name>[A-Z][^()]*?)(?: \((?P<tag>[0-9A-F]{4}),(?P<elem>[0-9A-F]{4})\))?"
# A code: (392012008, SCT, "Optical Coherence Tomography Scanner").
CODE = r'\((?P<code>[^,()]+), (?P<scheme>[A-Z0-9_.-]+), "[^"]*"\)'
# Several codes, any of which: "(111844, DCM, "...") or (111845, DCM, "...")".
ONE_CODE = re.compile(r'\(([^,()]+), ([A-Z0-9_.-]+), "[^"]*"\)')
CODES = rf'(?:either )?(?P<codes>{CODE}(?:(?:,| or|, or) {ONE_CODE.pattern})*)'

NUMBER = r"(?P<number>\d+)"
# Another attribute a condition names as a value: "points to Frame Time
# (0018,1063)", "includes the Tag for Frame Time Vector".
POINTEE = r"(?P<pointee>[A-Z][^()]*?)(?: \((?P<ptag>[0-9A-F]{4}),(?P<pelem>[0-9A-F]{4})\))?"
FORMS = [
    ("PresentWithValue", re.compile(
        rf"Required if {SUBJECT} is present (?:and has a [Vv]alue of|with a [Vv]alue of|with [Vv]alue|"
        rf"and has the [Vv]alue|and the [Vv]alue is|and equals|and is) {VALUES}\.?")),
    ("NotEmpty", re.compile(rf"Required if {SUBJECT} (?:is present and )?has a [Vv]alue\.?")),
    ("GreaterThan", re.compile(
        rf"Required if {SUBJECT} (?:is present and )?(?:is|has a [Vv]alue) greater than {NUMBER}\.?")),
    ("NonZero", re.compile(
        rf"Required if {SUBJECT} (?:is present and )?(?:is non-zero|has a non-zero [Vv]alue|is greater than zero)\.?")),
    ("Present", re.compile(rf"Required if {SUBJECT} is present\.?")),
    ("Absent", re.compile(rf"Required if {SUBJECT} is (?:absent|not present)\.?")),
    # "is not X" holds of an attribute that is absent; "equals other than
    # X" says it has a value, which is not X.
    ("NotValue", re.compile(
        rf"Required if {SUBJECT}(?: Value (?P<n>[1-9]))? (?:is not|is not equal to|does not equal|does not have a [Vv]alue of) {NOT_VALUES}\.?")),
    ("ContainsCode", re.compile(
        rf"Required if (?:one )?{SUBJECT} (?:contains an Item (?:with the [Vv]alue(?: of)?|with the Coded Entry Value|of Coded Entry Value)|"
        rf"contains Coded Entry Value|contains|Item value is|is|equals) {CODES}\.?")),
    ("OtherValue", re.compile(
        rf"Required if {SUBJECT}(?: Value (?P<n>[1-9]))? (?:equals other than|has a [Vv]alue other than|"
        rf"is other than|is present and is not|is present and does not equal|is present with a [Vv]alue other than) {VALUES}\.?")),
    ("Includes", re.compile(rf"Required if a [Vv]alue of {SUBJECT} (?:is|equals) {VALUES}\.?")),
    ("PointsTo", re.compile(
        rf"Required if {SUBJECT} (?:points to|includes the Tag for|includes the tag of|contains the Tag of|contains the Tag for) {POINTEE}\.?")),
    ("HasValue", re.compile(
        rf"Required if {SUBJECT}(?: Value (?P<n>[1-9]))? (?:has a [Vv]alue of|has the [Vv]alue|equals|is equal to|is|=) {VALUES}\.?")),
]

# "A and B are not present", "A, B and C are absent": each is absent.
ALL_ABSENT = re.compile(r"Required (?:only )?if (?P<list>.+?) (?:are|is) (?:both )?(?:absent|not present)\.?")
LISTED = re.compile(r"(?:the )?(?P<name>[A-Z][^()]*?) \((?P<tag>[0-9A-F]{4}),(?P<elem>[0-9A-F]{4})\)")


def sentences(paragraphs):
    out = []
    for p in paragraphs:
        p = re.sub(r"\.\.+", ".", p.strip())
        # "Required if ..., may be present otherwise." says what the two
        # sentences say; written so in many Functional Group Macro tables.
        p = re.sub(r"[,;] may be present otherwise(?:\.|$)", ". " + OTHERWISE, p)
        out += [s.strip() for s in SENTENCE_END.split(p) if s.strip()]
    return out


def parse_condition(paragraphs, siblings, described=False):
    """(form, condition) for a condition of a recognized form, or (reason,
    None). siblings are the names and tags of the rows of the table at the
    attribute's own depth, for a condition that names an attribute without
    its tag. described is set for an attribute's description, whose first
    sentence defines the attribute (PRESENCE_START)."""
    said = [normalized(x) for x in sentences(paragraphs)]
    definition = said[0] if described and said and not PRESENCE_START.match(said[0]) else None
    # "Required for first Item of Control Point Sequence, or if Gantry Angle
    # changes during Beam": in the first item, and in a later one only when
    # it changes, which the attribute's presence there says. Read as
    # required in the first item and allowed in the others.
    first = [x for x in said if FIRST_ITEM.fullmatch(x) or FIRST_ITEM_IF.fullmatch(x)]
    if len(first) == 1 and not any(x.startswith("Required if ") for x in said):
        for x in said:
            if x is not first[0] and x is not definition and x != OTHERWISE and not DEFAULT.match(x) \
                    and not NOT_PRESENCE.match(x) and ABOUT_PRESENCE.search(x):
                return "another sentence about presence", None
        cond = {"test": "FirstItem", "tag": "00000000", "value": 0, "values": [], "otherwise": True}
        m = FIRST_ITEM_IF.fullmatch(first[0])
        if m:
            form, clause = parse_clause("Required if " + m.group("clause"), siblings)
            if not clause:
                return form, None
            cond["and"] = [clause]
        return "FirstItem", cond
    required = [s for s in said if s.startswith("Required if ")]
    if len(required) != 1:
        return ("no condition sentence" if not required else "two condition sentences"), None
    otherwise = False
    for s in said:
        if s is required[0] or s is definition:
            continue
        if s == OTHERWISE or ALLOWED_IF.match(s):
            otherwise = True
        elif DEFAULT.match(s) or NOT_PRESENCE.match(s):
            continue
        elif ABOUT_PRESENCE.search(s):
            return "another sentence about presence", None
    form, cond = parse_clause(required[0], siblings)
    if cond:
        cond["otherwise"] = otherwise
        return form, cond
    # "Required if A is present and has a Value of YES and B is not present":
    # clauses of the forms above joined by "and", every one of which must
    # hold. Split only before a clause that names an attribute by its tag and
    # then tests it, so "is present and has a Value of" stays one clause.
    m = ALL_ABSENT.fullmatch(required[0])
    if m:
        listed = LISTED.findall(m.group("list"))
        rest = LISTED.sub("", m.group("list"))
        if len(listed) > 1 and re.fullmatch(r"(?:\s*(?:,|and|or|nor|neither|either|both)\s*)*", rest):
            conds = []
            for name, g, e in listed:
                if name.lower() not in names_by_tag.get(g + e, set()):
                    return "the name and the tag do not agree", None
                conds.append({"test": "Absent", "tag": g + e, "value": 0, "values": [], "otherwise": False})
            first = conds[0]
            first["and"] = conds[1:]
            first["otherwise"] = otherwise
            return "AllAbsent", first
    body = required[0][len("Required if "):]
    for joined, splitter in (("and", AND_CLAUSE), ("or", OR_CLAUSE)):
        clauses = splitter.split(body)
        if len(clauses) < 2:
            continue
        if joined == "or" and any(AND_CLAUSE.search(c) for c in clauses):
            return "no form matches a clause", None  # "A and B or C": how it groups is not said
        parsed = joined_clauses(clauses, joined, siblings)
        if parsed is None:
            return "no form matches a clause", None
        # A clause that is itself several joined by "or" (any of several
        # codes) is nested in an "and"; in an "or" its clauses are more of
        # the same. The first clause carries the rest, so it is one that
        # is not nested.
        if joined == "or":
            parsed = [x for c in parsed for x in [c] + c.pop("or", [])]
        else:
            parsed.sort(key=lambda c: "or" in c)
            if "or" in parsed[0]:
                return "no form matches a clause", None
        first = parsed[0]
        first[joined] = parsed[1:]
        first["otherwise"] = otherwise
        return joined.capitalize(), first
    return form, None


def joined_clauses(clauses, joined, siblings):
    """The conditions of clauses split at " and " or " or ", or None when one
    is of no form. A split inside a name ("Radiation Device Configuration
    and Commissioning Key Sequence (300A,065A) is absent") leaves a piece
    of no form; it is joined to the piece after it again."""
    out, pending = [], ""
    for c in clauses:
        piece = pending + (f" {joined} " if pending else "") + c
        _, cond = parse_clause("Required if " + piece, siblings)
        if cond:
            out.append(cond)
            pending = ""
        else:
            pending = piece
    if pending or len(out) < 2:
        return None
    return out


ORDINALS = {"first": 1, "second": 2, "third": 3, "fourth": 4}


def normalized(sentence):
    """A condition sentence in the words of the forms: "Required only if" is
    "Required if", "and if" is "and", "Name (gggg,eeee), Value 1 is" drops
    the comma, and "; may be present otherwise" is its own sentence."""
    # "Shall be present if", "Required when", "Required, if" say what
    # "Required if" says (PS3.5 7.4); "Required if Required if" is a
    # sentence whose first words PS3.3 repeats (C.8-103, C.8-125).
    s = re.sub(r"^(?:Required|Shall be present),? (?:only if|for images where|if|when) (?:Required if )?",
               "Required if ", sentence)
    # "Value 3 of Image Type (0008,0008) is", "The third Value of Image
    # Type (0008,0008) is": the form "Image Type (0008,0008) Value 3 is".
    # "Attribute Image Type (0008,0008)" names the attribute.
    s = re.sub(r"\b(?:the )?Value ([1-9]) of (?:the )?([A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\))", r"\2 Value \1", s)
    s = re.sub(r"\b[Tt]he (first|second|third|fourth) Value of ([A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\))",
               lambda m: f"{m.group(2)} Value {ORDINALS[m.group(1)]}", s)
    s = re.sub(r"(?<=^Required if )(?:the )?(?:Attribute|Value of) (?=[A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\))", "", s)
    # "is set to YES" is "is YES"; "is not zero" is "is non-zero"; "is
    # non-zero length", "is not zero length" and "is non-null" are "has a
    # Value"; "exists" is "is present".
    s = re.sub(r"\) is set to ", ") is ", s)
    s = re.sub(r"\) (?:is non-zero length|is not zero length|is non-null)(?=[.,]| and| or|$)", ") has a Value", s)
    s = re.sub(r"\) is not zero(?=[.,]| and| or|$)", ") is non-zero", s)
    s = re.sub(r"\) (?:exists|is included)(?=[.,]| and| or|$)", ") is present", s)
    s = re.sub(r"\) not present(?=[.,]| and| or|$)", ") is not present", s)
    s = re.sub(r"\) is greater than one(?=[.,]| and| or|$)", ") is greater than 1", s)
    s = re.sub(r"\) has a [Vv]alue of more than (?=\d)", ") is greater than ", s)
    # "Observer Type value is DEV": the attribute's value, named without
    # its tag.
    s = re.sub(r"(?<=^Required if )([A-Z][A-Za-z ]*?) value is ", r"\1 is ", s)
    # "A (gggg,eeee) and B (gggg,eeee) are not present" after another
    # clause: a clause on each.
    s = re.sub(r"(?<=, and )([A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\)) and ([A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\)) "
               r"are (not present|absent)", r"\1 is \3 and \2 is \3", s)
    # "the SOP Class UID of this instance is 1.2.840...": the attribute (PS3.3
    # C.8.2.3, Single-Frame CT Series), with its tag, and the UID quoted as
    # the other conditions on SOP Class UID have it.
    s = re.sub(r"(?<=^Required if )the SOP Class UID of this instance is (\d+(?:\.\d+)+)(?=[ .,]|$)",
               r'SOP Class UID (0008,0016) is "\1"', s)
    # "A is absent or not X": not X, which an absent attribute is not.
    s = re.sub(r"\) is absent or not (?=[A-Z0-9\"])", ") is not ", s)
    # "... and whose SOP Class UID (0008,0016) is one of the following: "1.2..." (CT Image Storage), ..."
    s = re.sub(r" and whose (?=[A-Z])", " and ", s)
    s = re.sub(r" is one of the following: ", " is ", s)
    s = re.sub(r"\band if (?=(?:the [Vv]alue of )?[A-Z])", "and ", s)
    s = re.sub(r"\), Value ([1-9]) ", r") Value \1 ", s)
    # "Name (gggg,eeee) Value is X": the attribute's value.
    s = re.sub(r"\) Value is ", ") is ", s)
    s = re.sub(r"\bthe value for ", "the Value of ", s)
    # "A is absent, or is present and has the Value NO": two clauses on A.
    m = re.fullmatch(r"Required if (?P<a>.+? \([0-9A-F]{4},[0-9A-F]{4}\)) is (?:absent|not present),? or "
                     r"(?:is present and )?(?P<rest>has (?:the|a) [Vv]alue(?: of)? .+)", s)
    if m:
        s = f"Required if {m.group('a')} is absent or {m.group('a')} {m.group('rest')}"
    # "A or B is present", "either A or B is present": each a clause.
    m = re.fullmatch(r"Required if (?:either )?(?P<a>[A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\)) or "
                     r"(?P<b>[A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\)) (?:is|are) present\.?", s)
    if m:
        s = f"Required if {m.group('a')} is present or {m.group('b')} is present."
    return s


# Splits a condition before " and <Name> (gggg,eeee) is|has|equals ...".
AND_CLAUSE = re.compile(r",? and (?=(?:the [Vv]alue of )?[A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\)(?: Value [1-9])? (?:is|has|equals)\b)")
# The same before " or <Name> (gggg,eeee) is|has|equals ...", for clauses of
# which any one holding is enough: "Required if A (gggg,eeee) is present or
# B (gggg,eeee) is present."
OR_CLAUSE = re.compile(r",? or (?=(?:the [Vv]alue of )?[A-Z][^()]*? \([0-9A-F]{4},[0-9A-F]{4}\)(?: Value [1-9])? (?:is|has|equals)\b)")


def tag_by_name(name, siblings):
    """The tag of an attribute a condition names without it: the row of
    that name beside the attribute, or else the one attribute of that name
    in all the tables generated; "" when there is none or more than one."""
    matches = {t for n, t in siblings if n == name}
    if not matches:
        matches = tags_by_name.get(name.lower(), set())
    return next(iter(matches)) if len(matches) == 1 else ""


def parse_clause(sentence, siblings):
    """(form, condition) for one "Required if" clause of a form above, or
    (reason, None)."""
    form, cond = parse_one(sentence.replace(" of this Frame ", " "), siblings)
    if cond and " of this Frame " in sentence:
        cond["frame"] = True
    return form, cond


def parse_one(sentence, siblings):
    for form, rx in FORMS:
        m = rx.fullmatch(sentence)
        if not m:
            continue
        name = m.group("name")
        if m.group("tag"):
            tg = m.group("tag") + m.group("elem")
            if name.lower() not in names_by_tag.get(tg, set()):
                return "the name and the tag do not agree", None
        else:
            tg = tag_by_name(name, siblings)
            if not tg:
                return "names an attribute without its tag", None
        values = []
        if "values" in m.groupdict() and m.group("values"):
            v = re.sub(r"^either ", "", m.group("values"))
            v = re.sub(r'(?<=") \([A-Za-z0-9 -]+\)', "", v)  # the name beside a UID
            values = [x.strip().strip('"') for x in re.split(r",? (?:or|and not|nor) |, ", v)]
            values = [re.sub(r" \([A-Za-z0-9 -]+\)$", "", x) for x in values]  # a name inside the quotes
        more = []
        if m.groupdict().get("code"):
            values = [m.group("code").strip(), m.group("scheme")]
            # Any of several codes: a clause on the same sequence for each.
            for code, scheme in ONE_CODE.findall(m.group("codes"))[1:]:
                more.append({"test": "ContainsCode", "tag": None, "value": 0, "values": [code.strip(), scheme],
                             "otherwise": False})
        if m.groupdict().get("number"):
            values = [m.group("number")]
        test = "Includes" if form == "PointsTo" else form
        if form == "NonZero":
            test, values = "GreaterThan", ["0"]
        if m.groupdict().get("pointee"):
            # A tag as an AT value is written as PS3.3 lists one: 00181063.
            pointee = m.group("pointee")
            if m.group("ptag"):
                ptg = m.group("ptag") + m.group("pelem")
                if pointee.lower() not in names_by_tag.get(ptg, set()):
                    return "the name and the tag do not agree", None
            else:
                ptg = tag_by_name(pointee, siblings)
                if not ptg:
                    return "names an attribute without its tag", None
            values = [ptg]
        n = int(m.groupdict().get("n") or 0)
        cond = {"test": test, "tag": tg, "value": n, "values": values, "otherwise": False}
        for c in more:
            c["tag"] = tg
        if more:
            cond["or"] = more
        return form, cond
    return "no form matches", None


condition_forms = {}  # form or reason -> count, for the numbers the generator reports


def condition_tags(c):
    """The tags a condition and its clauses name."""
    out = {c["tag"]} if c.get("tag") else set()
    for k in c.get("and", []) + c.get("or", []):
        out |= condition_tags(k)
    return out


def count(kind, form):
    condition_forms.setdefault(kind, {}).setdefault(form, 0)
    condition_forms[kind][form] += 1


for label, caption, section, rows in tables.values():
    for i, r in enumerate(rows):
        if r[0] != "attr" or r[9] is None:
            continue
        siblings = [(o[3], o[2]) for o in rows if o[0] == "attr" and o[1] == r[1] and "X" not in o[2]]
        form, cond = parse_condition(r[9], siblings, described=True)
        # "Required if the Rescale Type is not HU": a condition on the
        # attribute's own value says what it holds when present, not when
        # it is required.
        if cond and r[2] in condition_tags(cond):
            form, cond = "names the attribute itself", None
        count("attribute", form if cond else "prose: " + form)
        rows[i] = r[:9] + (cond,)

module_conditions = {}  # (IOD label, row) -> condition
for label, (name, tlabel, modules) in iods.items():
    for j, (mname, tid, usage, cond) in enumerate(modules):
        if usage != "Conditional":
            continue
        form, parsed = parse_condition([cond], [])
        count("module", form if parsed else "prose: " + form)
        module_conditions[(label, j)] = parsed

# Where a Functional Group Macro may be, when the usage says ("M - May not be
# used as a Shared Functional Group."). Said in no other words is said
# nowhere: the macro may be in either.
PER_FRAME_ONLY = re.compile(r"(?:may|shall) not be used as a shared functional group", re.I)
SHARED_ONLY = re.compile(r"may not be used as a per-frame functional group|shall be used as a shared functional group", re.I)
PLACEMENT = re.compile(r"[;.,]?\s*(?:may|shall) (?:not )?be used as an? (?:shared|per-frame) functional group"
                       r"(?: \(see for specialization\))?\.?", re.I)
fg_rows = {}  # IOD label -> [(macro, table id, usage, condition text, condition, placement)]
for label, (tlabel, groups) in functional_groups.items():
    out_rows = []
    for macro, tid, said in groups:
        m = re.match(r"^\s*([MCU])\s*[-–]?\s*", said)
        usage = USAGE.get(m.group(1) if m else "", "UserOption")
        placement = "Either"
        if PER_FRAME_ONLY.search(said):
            placement = "PerFrameOnly"
        elif SHARED_ONLY.search(said):
            placement = "SharedOnly"
        rest = PLACEMENT.sub("", said[m.end():] if m else said).strip()
        cond, parsed = "", None
        if usage == "Conditional":
            cond = rest
            form, parsed = parse_condition([rest], [])
            count("functional group", form if parsed else "prose: " + form)
        out_rows.append((macro, tid, usage, cond, parsed, placement))
    fg_rows[label] = (tlabel, out_rows)

# -------------------------------------------------------------------- output


def q(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


def tag_code(t):
    if "X" in t:
        value = int(t.replace("X", "0"), 16)
        mask = int("".join("0" if c == "X" else "F" for c in t), 16)
        return f"0x{value:08X}, 0x{mask:08X}"
    return f"0x{int(t, 16):08X}, 0xFFFFFFFF"


PLACEMENT_NAMES = {"Either": "SharedOrPerFrame", "SharedOnly": "SharedOnly", "PerFrameOnly": "PerFrameOnly"}
TEST_NAMES = {"Present": "IsPresent", "Absent": "IsAbsent", "HasValue": "HasValue",
              "PresentWithValue": "IsPresentWithValue", "NotValue": "IsNotValue", "OtherValue": "HasValueOtherThan",
              "GreaterThan": "IsGreaterThan", "NotEmpty": "IsNotEmpty", "Includes": "IncludesValue",
              "ContainsCode": "ContainsCode", "FirstItem": "IsFirstItem"}


def condition_code(c, inner=False):
    if not c:
        return "nil"
    fields = [f"Test: {TEST_NAMES[c['test']]}"]
    if c["test"] != "FirstItem":
        fields.append(f"Tag: 0x{int(c['tag'], 16):08X}")
    if c.get("frame"):
        fields.append("InFrame: true")
    if c["value"]:
        fields.append(f"Value: {c['value']}")
    if c["values"]:
        fields.append(f"Values: []string{{{', '.join(q(v) for v in c['values'])}}}")
    if c["otherwise"]:
        fields.append("Otherwise: true")
    if c.get("and"):
        fields.append("And: []Condition{" + ", ".join(condition_code(a, True) for a in c["and"]) + "}")
    if c.get("or"):
        fields.append("Or: []Condition{" + ", ".join(condition_code(a, True) for a in c["or"]) + "}")
    return ("{" if inner else "&Condition{") + ", ".join(fields) + "}"


out = [f"""// Code generated by scripts/gen/iod-tables.py from DICOM PS3.3 {edition3} and PS3.4
// {edition4} (the DocBook XML NEMA publishes). DO NOT EDIT.
// DICOM edition: {edition3}

package validate

// standardEdition is the edition of PS3.3 the tables are generated from.
const standardEdition = {q(edition3)}

// sopClassIODs names the IOD of each Storage SOP class, by the section of PS3.3
// that defines it (PS3.4 Table B.5-1). {len(sop_classes)} SOP classes; those whose IOD
// has no table here are left out.
var sopClassIODs = map[string]string{{"""]
for uid, name, target in sop_classes:
    sec = ids3.get(target)
    if sec is not None and label_of(sec) in iods:
        out.append(f"\t{q(uid)}: {q(label_of(sec))}, // {name}")
    else:
        sec2, tab = iod_table(target)
        if tab is not None and label_of(sec2) in iods:
            out.append(f"\t{q(uid)}: {q(label_of(sec2))}, // {name}")
out.append("}\n")

out.append(f"// iods are the IOD module tables of PS3.3 Annex A: {len(iods)} IODs.")
out.append("var iods = map[string]*IOD{")
for label in sorted(iods):
    name, tlabel, modules = iods[label]
    out.append(f"\t{q(label)}: {{Name: {q(name)}, Section: {q(label)}, Table: {q(tlabel)}, Modules: []ModuleUsage{{")
    for j, (mname, tid, usage, cond) in enumerate(modules):
        when = condition_code(module_conditions.get((label, j)))
        out.append(f"\t\t{{{q(mname)}, {q(tables[tid][0] if tid in tables else '')}, {usage}, {q(cond)}, {when}}},")
    if label not in fg_rows:
        out.append("\t}},")
        continue
    fglabel, rows = fg_rows[label]
    out.append(f"\t}}, FunctionalGroupsTable: {q(fglabel)}, FunctionalGroups: []FunctionalGroup{{")
    for macro, tid, usage, cond, parsed, placement in rows:
        out.append(f"\t\t{{{q(macro)}, {q(tables[tid][0] if tid in tables else '')}, {usage}, {q(cond)}, "
                   f"{condition_code(parsed)}, {PLACEMENT_NAMES[placement]}}},")
    out.append("\t}},")
out.append("}\n")

out.append(f"// tables are the module and macro attribute tables of PS3.3, by label: {len(tables)} tables.")
out.append("var tables = map[string]*Table{")
for tid in sorted(tables, key=lambda k: tables[k][0] or ""):
    label, caption, section, rows = tables[tid]
    if not label:
        continue
    out.append(f"\t{q(label)}: {{Name: {q(caption)}, Section: {q(section)}, Rows: []Row{{")
    for k, r in enumerate(rows):
        if r[0] == "include":
            _, depth, target, cond = r
            tl = tables.get(target, (None,))[0]
            if tl:
                c = f", Condition: {q(cond)}" if cond else ""
                out.append(f"\t\t{{Depth: {depth}, Include: {q(tl)}{c}}},")
            continue
        _, depth, tg, name, typ, cond, lists, source, items, when = r
        fields = [f"Depth: {depth}" if depth else "", f"Tag: {tag_code(tg).split(',')[0]}",
                  f"Mask: {tag_code(tg).split(', ')[1]}" if "X" in tg else "",
                  f"Name: {q(name)}", f"Type: Type{typ}"]
        if cond:
            fields.append(f"Condition: {q(cond)}")
        if lists:
            vs = []
            for n in sorted(lists):
                enum, terms = lists[n]
                vs.append(f"{{Value: {n}, Enumerated: {'true' if enum else 'false'}, Terms: []string{{{', '.join(q(x) for x in terms)}}}}}")
            fields.append(f"Values: []ValueList{{{', '.join(vs)}}}")
            if source:
                fields.append(f"ValuesFrom: {q(source)}")
        if items[2]:
            fields.append(f"Items: &ItemCount{{Min: {items[0]}, Max: {items[1]}}}")
        if when:
            fields.append(f"When: {condition_code(when)}")
        if (tid, k) in type_overrides:
            fields.append("OverridesType: true")
        if (tid, k) in context_groups:
            n, defined = context_groups[(tid, k)]
            fields.append(f"ContextGroup: {n}")
            if defined:
                fields.append("ContextGroupDefined: true")
        out.append("\t\t{" + ", ".join(f for f in fields if f) + "},")
    out.append("\t}},")
out.append("}\n")

# The Samples per Pixel each Photometric Interpretation may be used with, from
# the sentence PS3.3 C.7.6.3.1.2 gives each term: "may be used only when
# Samples per Pixel (0028,0002) has a Value of 3", or for YBR_FULL_422 "hence
# Samples per Pixel (0028,0002) has a Value of 3". A term without that
# sentence (a retired one, XYB) is left out.
photometric_samples = []
pi_section = ids3.get("sect_C.7.6.3.1.2")
if pi_section is not None:
    for entry in pi_section.iter(D + "varlistentry"):
        term, body = entry.find(D + "term"), entry.find(D + "listitem")
        if term is None or body is None:
            continue
        m = re.search(r"(?:only when|hence) Samples per Pixel \(0028,0002\) has a Value of (\d+)", text(body))
        if m:
            photometric_samples.append((text(term), int(m.group(1))))
out.append("// photometricSamples is the Samples per Pixel (0028,0002) each Photometric")
out.append("// Interpretation may be used with (PS3.3 C.7.6.3.1.2): "
           f"{len(photometric_samples)} terms.")
out.append("var photometricSamples = map[string]int{")
for term, n in photometric_samples:
    out.append(f"\t{q(term)}: {n},")
out.append("}")
print("\n".join(out))
print(f"photometric interpretations with their Samples per Pixel: {len(photometric_samples)}", file=sys.stderr)
print(f"PS3.3 {edition3}: {len(sop_classes)} SOP classes, {len(iods)} IODs, {len(tables)} tables",
      file=sys.stderr)
print(f"code sequences with a context group: {len(context_groups)}, "
      f"{sum(1 for _, d in context_groups.values() if d)} of them defined (DCID)", file=sys.stderr)
for kind in ("attribute", "module", "functional group"):
    forms = condition_forms.get(kind, {})
    print(f"{kind} conditions: {sum(forms.values())}", file=sys.stderr)
    for form, n in sorted(forms.items(), key=lambda kv: (kv[0].startswith("prose"), -kv[1])):
        print(f"  {form}: {n}", file=sys.stderr)

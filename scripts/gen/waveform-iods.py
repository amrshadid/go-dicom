#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Generate waveforms/gen_iods.go from PS3.3 A.34 and PS3.4 Table B.5-1.

Each waveform IOD of PS3.3 Annex A.34 states, in the subsections of its
"Specialization" (A.34.n.4.k), the Modality, how many Waveform Sequence items
it takes, how many channels, the sampling frequency and the Waveform Sample
Interpretation it allows, and for some the number of samples. PS3.4 Table
B.5-1 names the Storage SOP class of each IOD. This reads the standard's
DocBook source, as published at

    https://dicom.nema.org/medical/dicom/2026d/source/docbook/part03/part03.xml
    https://dicom.nema.org/medical/dicom/2026d/source/docbook/part04/part04.xml

and writes one row per IOD that has a Storage SOP class (the Real-Time Audio
Waveform IOD, A.34.11, is streamed and has none). Only what the sentences
state in numbers is taken; a sentence that says "not constrained" leaves its
limit at zero, and a rule that is prose only (the Channel Source code
lists, the annotation codes, the position values of A.34.17) is not read.
A sentence in a form this does not know stops the run, so an edition that
words a limit differently is noticed rather than skipped.

    python3 scripts/gen/waveform-iods.py part03.xml part04.xml | gofmt > waveforms/gen_iods.go

scripts/gen/standard.sh <edition> runs it with the other generators over one edition.

Needs: Python 3, standard library only (run by scripts/gen/standard.sh).
"""
import re
import sys
import xml.etree.ElementTree as ET

DB = "{http://docbook.org/ns/docbook}"
XML_ID = "{http://www.w3.org/XML/1998/namespace}id"

BITS = {"SB": 8, "UB": 8, "MB": 8, "AB": 8, "SS": 16, "US": 16, "SL": 32, "UL": 32, "SV": 64, "UV": 64}
WORDS = {"one": 1, "two": 2, "three": 3, "four": 4}


def text(e):
    return " ".join("".join(e.itertext()).split())


def number(s):
    return float(s.replace(",", ""))


def count(s):
    s = s.lower()
    return WORDS[s] if s in WORDS else int(s)


def first_sentence(s):
    return re.split(r"(?<=[a-z0-9\)])\.\s", s, maxsplit=1)[0]


def edition_of(root):
    return re.search(r"(\d{4}[a-z])", text(root.find(DB + "subtitle"))).group(1)


def limits(sentence):
    """(low, high, list) of one sentence: "between 1 and 5, inclusive",
    "less than or equal to 400", "shall be 8000", "shall be 1 or 2",
    "is not constrained" (all zero)."""
    s = sentence
    if re.search(r"\b(not|un)\s?constrained\b", s) or re.search(r"\bunconstrained\b", s):
        return 0, 0, None
    m = re.search(r"between ([\d,\.]+) and ([\d,\.]+)", s)
    if m:
        return number(m.group(1)), number(m.group(2)), None
    m = re.search(r"less than or equal to\s*([\d,\.]+)", s)
    if m:
        return 0, number(m.group(1)), None
    m = re.search(r"shall be\s*(one|two|three|four|[\d,]+(?:\.\d+)?)(?: or (one|two|three|four|\d+))?(?![\d\w])", s)
    if m:
        low = number(m.group(1)) if m.group(1)[0].isdigit() else count(m.group(1))
        if m.group(2):
            high = count(m.group(2))
            return low, high, [int(low), high]
        return low, low, None
    return None


def main():
    r3 = ET.parse(sys.argv[1]).getroot()
    r4 = ET.parse(sys.argv[2]).getroot()
    edition = edition_of(r3)
    assert edition == edition_of(r4), "part03 and part04 are of different editions"
    ids3 = {e.get(XML_ID): e for e in r3.iter() if e.get(XML_ID)}
    ids4 = {e.get(XML_ID): e for e in r4.iter() if e.get(XML_ID)}

    classes = []  # (uid, name, section id)
    for tr in ids4["table_B.5-1"].find(DB + "tbody"):
        tds = tr.findall(DB + "td")
        if len(tds) < 3:
            continue
        olink = tds[2].find(".//" + DB + "olink")
        if olink is None or not (olink.get("targetptr") or "").startswith("sect_A.34."):
            continue
        classes.append((text(tds[1]), text(tds[0]), olink.get("targetptr")))

    rows = []
    for uid, name, sect in classes:
        sec = ids3[sect]
        title = text(sec.find(DB + "title"))
        spec = {"uid": uid, "name": name, "section": sect[len("sect_"):], "iod": title,
                "modality": "", "formats": [], "items": (0, 0), "channels": (0, 0), "counts": None,
                "total": 0, "samples": 0, "freq": (0.0, 0.0)}
        for sub in sec.iter(DB + "section"):
            sid = sub.get(XML_ID) or ""
            m = re.fullmatch(re.escape(sect) + r"\.4\.\d+", sid)
            if not m:
                continue
            head = text(sub.find(DB + "title"))
            body = " ".join(text(p) for p in sub.findall(DB + "para"))
            first = first_sentence(body)
            if head == "Modality":
                spec["modality"] = re.search(r"shall be ([A-Z]+)", first).group(1)
            elif head.startswith("Waveform Sequence"):
                got = limits(first)
                assert got, (sect, first)
                spec["items"] = (int(got[0]), int(got[1]))
            elif head in ("Number of Waveform Channels", "Number of Channels"):
                got = limits(first)
                if got is None:
                    # "depends on the measurement type" (A.34.17): prose only
                    assert "depends on" in first, (sect, first)
                    continue
                spec["channels"] = (int(got[0]), int(got[1]))
                spec["counts"] = got[2]
                t = re.search(r"total number of channels[^.]*shall not exceed (\d+)", body)
                if t:
                    spec["total"] = int(t.group(1))
            elif head == "Number of Waveform Samples":
                t = re.search(r"less than or equal to (\d+)", first)
                assert t, (sect, first)
                spec["samples"] = int(t.group(1))
            elif head == "Sampling Frequency":
                got = limits(first)
                assert got, (sect, first)
                spec["freq"] = (got[0], got[1])
            elif head == "Waveform Sample Interpretation":
                found = re.findall(r"\b(SB|UB|MB|AB|SS|US|SL|UL|SV|UV)\b", body)
                assert found, (sect, body)
                for f in found:
                    if f not in spec["formats"]:
                        spec["formats"].append(f)
        assert spec["modality"] and spec["formats"] and spec["freq"] is not None, spec
        rows.append(spec)

    out = [f"""// Code generated by scripts/gen/waveform-iods.py from DICOM PS3.3 {edition}
// Annex A.34 and PS3.4 {edition} Table B.5-1. DO NOT EDIT.
// DICOM edition: {edition}

package waveforms

// Edition is the edition of the DICOM Standard the waveform IOD limits are
// generated from.
const Edition = "{edition}"

// iodSpecs are the limits PS3.3 A.34 states for each IOD that has a Waveform
// Storage SOP class, in the order of PS3.4 Table B.5-1: {len(rows)} IODs. A
// limit of zero is one the standard does not state.
var iodSpecs = []iodSpec{{"""]
    for s in rows:
        formats = ", ".join("{%d, %s}" % (BITS[f], gostr(f)) for f in s["formats"])
        counts = "nil" if not s["counts"] else "[]int{%s}" % ", ".join(str(c) for c in s["counts"])
        out.append(
            "\t{UID: %s, Section: %s, Modality: %s, Formats: []SampleFormat{%s},\n"
            "\t\tMinItems: %d, MaxItems: %d, MinChannels: %d, MaxChannels: %d, ChannelCounts: %s, MaxTotalChannels: %d,\n"
            "\t\tMaxSamples: %d, MinFrequency: %s, MaxFrequency: %s}," % (
                gostr(s["uid"]), gostr(s["section"]), gostr(s["modality"]), formats,
                s["items"][0], s["items"][1], s["channels"][0], s["channels"][1], counts, s["total"],
                s["samples"], flt(s["freq"][0]), flt(s["freq"][1])))
    out.append("}")
    print("\n".join(out))
    print(f"{len(rows)} waveform IODs, edition {edition}", file=sys.stderr)


def gostr(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


def flt(x):
    return ("%d" % x) if x == int(x) else repr(x)


main()

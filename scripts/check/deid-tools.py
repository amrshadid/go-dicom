#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Run another de-identifier on DICOM files, for anonymize's cross-tool test.

    python -I scripts/check/deid-tools.py TOOL OUTDIR FILE...

TOOL is "deid" (pydicom deid with its default recipe, as replace_identifiers
applies it when given none) or "dicom-anonymizer" (its PS3.15 Table E.1-1
Basic Profile, from the table of the 2026c edition it carries). Each FILE is
written to OUTDIR under its index in the list, as N.dcm. The script prints,
as JSON, {FILE: "N.dcm"} for each file written and {FILE: "error: ..."} for
each file the tool refused, so that the test can tell a refusal from a
removal.

Needs: a Python with scripts/requirements/deid.txt installed.
"""

import json
import os
import sys


def run_deid(src, dst):
    from deid.dicom import replace_identifiers

    ds = replace_identifiers(dicom_files=[src], save=False)[0]
    ds.save_as(dst)


def run_dicom_anonymizer(src, dst):
    from dicomanonymizer.simpledicomanonymizer import (
        anonymize_dicom_file,
        initialize_actions,
    )

    anonymize_dicom_file(
        src, dst, base_rules_gen=lambda: initialize_actions("dicomfields_2026c")
    )


def main():
    tool, outdir, files = sys.argv[1], sys.argv[2], sys.argv[3:]
    run = {"deid": run_deid, "dicom-anonymizer": run_dicom_anonymizer}[tool]
    result = {}
    for i, src in enumerate(files):
        name = "%d.dcm" % i
        try:
            run(src, os.path.join(outdir, name))
            result[src] = name
        except Exception as e:  # a refusal is reported, not fatal
            result[src] = "error: %s: %s" % (type(e).__name__, e)
    sys.stdout.write("\n" + json.dumps(result) + "\n")


if __name__ == "__main__":
    main()

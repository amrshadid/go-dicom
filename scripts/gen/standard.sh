#!/bin/sh
# SPDX-License-Identifier: MIT
# Regenerate every table taken from the DICOM Standard, from one edition.
#
#     scripts/gen/standard.sh 2026d
#
# Downloads the DocBook XML of PS3.3, PS3.4, PS3.6, PS3.15 and PS3.16 of the
# edition from https://dicom.nema.org/medical/dicom/<edition>/source/docbook/,
# and pydicom's source at the tag named below for the private dictionary,
# checks each against the SHA-256 recorded in scripts/gen/standard.sha256, runs
# every generator and gofmts what they wrote. Over the edition the files were
# generated from, it reproduces them byte for byte; internal/repocheck/standard_edition_test.go
# fails when the generated files do not all name one edition.
#
# An edition with no sums recorded yet is refused; STANDARD_RECORD=1 records
# the sums of what was downloaded instead, for the commit that moves to it.
# STANDARD_BASE replaces the download location of the parts (see below).
# Downloads are kept in $STANDARD_CACHE (default: a directory under $TMPDIR)
# and reused when their sums still match. The XML is not kept in the
# repository.
#
# The generators are Python 3 (standard library only); gofmt and curl are
# needed too.
#
# Needs: curl, tar, python3, go, and sha256sum or shasum.
set -eu

if [ $# -ne 1 ]; then
	echo "usage: $0 <edition>, such as 2026d" >&2
	exit 2
fi
edition=$1
case $edition in
[0-9][0-9][0-9][0-9][a-z]) ;;
*)
	echo "$0: $edition is not an edition (four digits and a letter, such as 2026d)" >&2
	exit 2
	;;
esac

# The private dictionary is not part of the standard and has no edition: it
# is pydicom's table, which pydicom generates from GDCM's. The release it is
# taken from is pinned here and named in tag.PrivateDictionarySource.
pydicom=v3.0.2

repo=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=scripts/lib/sh/download.sh
. "$repo/scripts/lib/sh/download.sh"
sums=$repo/scripts/gen/standard.sha256
cache=${STANDARD_CACHE:-${TMPDIR:-/tmp}/go-dicom-standard}
mkdir -p "$cache/$edition"

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
else
	sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

# fetch NAME URL: download URL to $cache/NAME unless a copy with the recorded
# sum is there, then check the sum (or record it under STANDARD_RECORD=1).
fetch() {
	name=$1
	url=$2
	file=$cache/$name
	want=$(awk -v n="$name" '$2 == n { print $1 }' "$sums")
	if [ -z "$want" ] || [ ! -f "$file" ] || [ "$(sha256 "$file")" != "$want" ]; then
		echo "downloading $url" >&2
		download "$url" "$file.part"
		mv "$file.part" "$file"
	fi
	got=$(sha256 "$file")
	if [ -z "$want" ]; then
		if [ "${STANDARD_RECORD:-}" != 1 ]; then
			echo "$0: no SHA-256 recorded for $name in scripts/gen/standard.sha256;" >&2
			echo "  rerun with STANDARD_RECORD=1 to record $got" >&2
			exit 1
		fi
		printf '%s  %s\n' "$got" "$name" >>"$sums"
		echo "recorded $got  $name" >&2
	elif [ "$got" != "$want" ]; then
		echo "$0: $name has SHA-256 $got; scripts/gen/standard.sha256 records $want" >&2
		exit 1
	fi
}

# The newest edition is sometimes served only as "current" before its own
# directory is published; STANDARD_BASE names that place. The sums recorded
# for the edition still pin what is read, and each generator takes the
# edition from the XML's own title.
base=${STANDARD_BASE:-https://dicom.nema.org/medical/dicom/$edition/source/docbook}
for part in 03 04 06 15 16; do
	fetch "$edition/part$part.xml" "$base/part$part/part$part.xml"
done
fetch "pydicom-$pydicom.tar.gz" "https://github.com/pydicom/pydicom/archive/refs/tags/$pydicom.tar.gz"

xml=$cache/$edition
src=$cache/pydicom-$pydicom
rm -rf "$src"
mkdir -p "$src"
tar -xzf "$cache/pydicom-$pydicom.tar.gz" -C "$src" --strip-components 1

cd "$repo"
trap 'rm -f ./*/*.go.new' EXIT
python3 -I scripts/gen/ps36-tables.py "$xml/part06.xml" .
python3 -I scripts/gen/iod-tables.py "$xml/part03.xml" "$xml/part04.xml" >validate/tables.go.new
python3 -I scripts/gen/ps315-table.py "$xml/part15.xml" anonymize/ps315_content_table.go.new >anonymize/ps315_table.go.new
python3 -I scripts/gen/safe-private-table.py "$xml/part15.xml" >anonymize/safe_private_table.go.new
python3 -I scripts/gen/private-dictionary.py "$src/src" "pydicom $pydicom (GDCM)" >tag/gen_private_dictionary.go.new
python3 -I scripts/gen/charset-terms.py "$xml/part03.xml" >charset/gen_terms.go.new
python3 -I scripts/gen/waveform-iods.py "$xml/part03.xml" "$xml/part04.xml" >waveforms/gen_iods.go.new
python3 -I scripts/gen/ps316-cids.py "$xml/part16.xml" >codes/gen_cids.go.new
python3 -I scripts/gen/sr-relationships.py "$xml/part03.xml" "$xml/part04.xml" "$xml/part06.xml" >sr/gen_relationships.go.new
python3 -I scripts/gen/directory-records.py "$xml/part03.xml" "$xml/part04.xml" >fileset/gen_record_types.go.new
for f in validate/tables.go anonymize/ps315_table.go anonymize/ps315_content_table.go anonymize/safe_private_table.go \
	tag/gen_private_dictionary.go charset/gen_terms.go waveforms/gen_iods.go codes/gen_cids.go sr/gen_relationships.go fileset/gen_record_types.go; do
	mv "$f.new" "$f"
done
gofmt -w tag/gen_dictionary.go tag/gen_private_dictionary.go uid/gen_registry.go \
	validate/tables.go anonymize/ps315_table.go anonymize/ps315_content_table.go anonymize/safe_private_table.go charset/gen_terms.go waveforms/gen_iods.go \
	codes/gen_cids.go sr/gen_relationships.go fileset/gen_record_types.go
rm -rf "$src"
echo "generated from DICOM $edition and pydicom $pydicom" >&2

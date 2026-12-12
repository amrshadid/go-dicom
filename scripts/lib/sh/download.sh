#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Defines download, for the scripts that fetch large files from outside
# servers; source it:
#
#   . scripts/lib/sh/download.sh
#   download URL FILE
#
# A transfer that stalls is given up and tried again rather than left to
# hang the job: under 10 KiB/s for a minute is a stall, and a connection is
# given 30 seconds. Each try starts the file over, and after five failures
# download fails, as curl -f does for an HTTP error.
#
# Needs: curl 7.71 or later (--retry-all-errors).

download() {
  curl -fsSL --connect-timeout 30 --speed-limit 10240 --speed-time 60 \
    --retry 5 --retry-delay 10 --retry-all-errors -o "$2" "$1"
}

#!/bin/sh
# Run from the repository root. TMPDIR must be on the approved host scratch volume.
set -eu
: "${TMPDIR:?set TMPDIR to the host scratch directory}"
root=$(pwd)
stage=$(mktemp -d "${TMPDIR%/}/harnessdoctor-legacy.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
git archive 06f868c86a55ba65ae40fe3c851639996f2f1471 | tar -x -C "$stage"
cp "$root/testdata/legacy-collector/server_test.go.txt" "$stage/legacy_gap_test.go"
HD_LEGACY_EXPORT_DIR="$stage" go test -run '^TestExportLegacyCompatibilityPayload$' -count=1 .
(cd "$stage" && go test -race -run '^TestCurrentWireHistoricalHandler$' -count=1 -v .)

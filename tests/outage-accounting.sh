#!/bin/sh
# Accounts for the events of a server outage. Given the ids the collector
# published locally during the outage (one per line, "DEVICE-OFFSET") and the
# ids the server holds for the same span, it reports lost ids (local, not on
# the server), duplicate ids (more than once on the server), and ids the
# server has that were never published. Exit 0 only if all three are none.
#
#   tests/outage-accounting.sh LOCAL_IDS SERVER_IDS
set -eu
[ $# -eq 2 ] || { echo "usage: $0 LOCAL_IDS SERVER_IDS" >&2; exit 2; }
t=$(mktemp -d "${TMPDIR:-/tmp}/outage.XXXXXX")
trap 'rm -r "$t"' EXIT
sort "$1" > "$t/local"
sort "$2" > "$t/server"
sort -u "$t/local" > "$t/local.u"
sort -u "$t/server" > "$t/server.u"
comm -23 "$t/local.u" "$t/server.u" > "$t/lost"
comm -13 "$t/local.u" "$t/server.u" > "$t/foreign"
uniq -d "$t/server" > "$t/dup"
n() { wc -l < "$1" | tr -d ' '; }
echo "local $(n "$t/local.u") ids, server $(n "$t/server.u") ids: lost $(n "$t/lost"), duplicated $(n "$t/dup"), not published $(n "$t/foreign")"
[ ! -s "$t/lost" ] && [ ! -s "$t/dup" ] && [ ! -s "$t/foreign" ] || { echo "OUTAGE ACCOUNTING FAILED"; exit 1; }
echo "OUTAGE ACCOUNTING PASSED"

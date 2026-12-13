#!/bin/sh
set -eu
: "${TMPDIR:?set TMPDIR to the host scratch directory}"
root=$(pwd)
stage=$(mktemp -d "${TMPDIR%/}/harnessdoctor-checkpoint.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
mkdir "$stage/old" "$stage/outbox"
git archive 2d9c60e | tar -x -C "$stage/old"
cp "$root/testdata/legacy-checkpoint/rollback_test.go.txt" "$stage/old/rollback_fixture_test.go"
cp "$root/testdata/legacy-checkpoint/fenced_test.go.txt" "$stage/old/fenced_fixture_test.go"
export HD_CHECKPOINT_FIXTURE="$stage/outbox"
HD_CHECKPOINT_MODE=write go test -race -run '^TestCheckpointRollbackFixture$' -count=1 .
(cd "$stage/old" && go test -race -run '^TestRollbackCheckpointFixture$' -count=1 .)
HD_CHECKPOINT_MODE=verify go test -race -run '^TestCheckpointRollbackFixture$' -count=1 .
export HD_FENCED_FIXTURE="$stage/fenced"
go test -race -run '^TestCreateFencedFixture$' -count=1 .
(cd "$stage/old" && go test -race -run '^TestOldCollectorRejectsFencedFixture$' -count=1 .)
go test -race -run '^TestFencedFixtureStillReadable$' -count=1 .

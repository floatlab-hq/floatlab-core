#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
shellcheck tests/zfsbackup/*.sh tests/zfsbackup/fixtures/*
go test -race -count=1 ./pkg/zfsbackup/... ./cmd/flzfs/...
go vet ./pkg/zfsbackup/... ./cmd/flzfs/...
exec tests/zfsbackup/e2e.sh "$@"

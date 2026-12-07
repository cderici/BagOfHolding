#!/bin/sh
# Runs Depot for development on 127.0.0.1:8080 with the made-up items of
# cmd/depot/testdata/dev-items.csv and prints an enrollment link for the
# user "Dev". It runs inside scripts/with-postgres.sh ("make dev"), which
# provides the database. Each command reads the database URL from its
# standard input, so the URL never lands in a file or a command line.
# DEPOT_PUBLIC_URL may name another public address; the default is
# http://localhost:8080.
set -eu

export DEPOT_DATABASE_URL_FILE=/dev/stdin
export DEPOT_PUBLIC_URL="${DEPOT_PUBLIC_URL:-http://localhost:8080}"
export DEPOT_LISTEN=127.0.0.1:8080

depot() { printf '%s\n' "$DEPOT_TEST_DATABASE_URL" | go run ./cmd/depot "$@"; }

depot admin import cmd/depot/testdata/dev-items.csv
depot admin enroll --name Dev
depot serve

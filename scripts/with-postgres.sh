#!/bin/sh
# Runs a command next to a throwaway Postgres: it starts a container bound
# to 127.0.0.1 with its data in tmpfs, exports DEPOT_TEST_DATABASE_URL,
# runs the command, and removes the container.
set -eu

image=postgres:17.12@sha256:97fb53376be3e4fb1a8a61421daa69dcc3bf2fa39bda3259f5245f9a455af1a9
password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
name="depot-test-$$"

cleanup() { docker rm -f "$name" >/dev/null 2>&1 || true; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

docker run -d --rm --name "$name" -e POSTGRES_PASSWORD="$password" \
	--tmpfs /var/lib/postgresql/data -p 127.0.0.1::5432 "$image" >/dev/null

# During initialization Postgres runs without TCP and then restarts, so
# readiness is a query over TCP. The wait is bounded to 60 seconds.
tries=0
until docker exec -e PGPASSWORD="$password" "$name" \
	psql -h 127.0.0.1 -U postgres -tAc 'SELECT 1' >/dev/null 2>&1; do
	tries=$((tries + 1))
	if [ "$tries" -ge 120 ]; then
		echo "with-postgres: Postgres did not start within 60 seconds" >&2
		exit 1
	fi
	sleep 0.5
done

port=$(docker port "$name" 5432/tcp | head -n 1 | sed 's/.*://')
DEPOT_TEST_DATABASE_URL="postgres://postgres:$password@127.0.0.1:$port/postgres?sslmode=disable" "$@"

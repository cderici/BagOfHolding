#!/bin/sh
# Browser end-to-end test against the compose stack of deploy/, set up the
# way deploy/README.md describes (the URL file owned by 65532, mode 400),
# next to a throwaway Postgres. Needs Docker with the compose plugin, curl,
# and the network for the images and npm. Run it through "make e2e".
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
busybox=busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
playwright=mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5

# The settings compose reads; no setting of the calling shell leaks in.
unset DEPOT_TITLE DEPOT_TRUSTED_PROXIES DEPOT_MAX_PHOTO_BYTES
export DEPOT_IMAGE=depot:e2e
export DEPOT_BIND=127.0.0.1
export DEPOT_PORT="${DEPOT_E2E_PORT:-18081}"
# Playwright shares the Depot container's network and opens this address.
export DEPOT_PUBLIC_URL=http://localhost:8080
E2E_DB_PASSWORD=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
export E2E_DB_PASSWORD

# The project directory e2e/ makes the compose file's ./depot_db point to
# e2e/depot_db; with the empty env file, no .env file is read.
compose() {
	docker compose --project-directory "$repo/e2e" --env-file /dev/null -p depot-e2e \
		-f "$repo/deploy/compose.yaml" -f "$repo/e2e/compose.e2e.yaml" "$@"
}

# The URL file belongs to 65532 while the test runs. Afterwards a container
# empties it and gives it back to the calling user.
cleanup() {
	compose down --volumes >/dev/null 2>&1 || true
	docker run --rm -v "$repo/e2e:/w" "$busybox" \
		sh -c ": > /w/depot_db && chown $(id -u):$(id -g) /w/depot_db && chmod 600 /w/depot_db" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

docker build -t depot:e2e "$repo"

# The URL goes through standard input, so the password is in no process list.
printf 'postgres://postgres:%s@db:5432/postgres?sslmode=disable\n' "$E2E_DB_PASSWORD" |
	docker run --rm -i -v "$repo/e2e:/w" "$busybox" \
		sh -c 'cat > /w/depot_db && chown 65532:65532 /w/depot_db && chmod 400 /w/depot_db'

compose up -d --no-build
tries=0
until curl -fs "http://127.0.0.1:$DEPOT_PORT/readyz" >/dev/null; do
	tries=$((tries + 1))
	if [ "$tries" -ge 120 ]; then
		compose logs
		echo "e2e: Depot did not become ready within 60 seconds" >&2
		exit 1
	fi
	sleep 0.5
done

# The guide's import command, in the read-only container.
compose exec -T depot /depot admin import - < "$repo/e2e/testdata/items.csv"
link=$(compose exec -T depot /depot admin enroll --name e2e | tail -n 1)

# Run as the calling user, so node_modules and the test results stay its own.
# With --init and TINI_KILL_PROCESS_GROUP, Ctrl-C stops npm and Playwright.
docker run --rm --init -e TINI_KILL_PROCESS_GROUP=1 \
	--network "container:$(compose ps -q depot)" --ipc=host --user "$(id -u):$(id -g)" \
	-v "$repo/e2e:/e2e" -w /e2e \
	-e ENROLL_LINK="$link" -e HOME=/tmp -e npm_config_cache=/tmp/npm \
	"$playwright" sh -c 'npm ci --no-audit --no-fund --silent && npx playwright test'

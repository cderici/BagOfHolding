# Depot

Depot is a self-hosted web app for a household's stored things: numbered boxes in a garage, an attic or closets, and things that don't fit in a box (tires, framed pictures, luggage). It records what each box holds, where it is, whose it is, and photos of it. A search box finds the box that holds something, even when the query has a typo or uses Turkish letters differently.

Status: the first version is complete. The whole design is in [DESIGN.md](DESIGN.md) (search, data model, API, security), and work agreed for later is in [BACKLOG.md](BACKLOG.md).

## What it does

- Search as you type. It tolerates typos and Turkish letters ("cocuk" finds "Çocuk"), and filters by owner, category, tag and location.
- An item page with the box's contents, its place, its owners and tags, and its photos.
- Adding and editing items from a phone, with photos from the camera or the gallery.
- When two people edit the same item at once, the second save merges both changes field by field, and asks only where both changed the same field.
- Sign-in with passkeys, for several people. Each item shows who changed it last, and when.
- Deleting an item keeps it in the database. The app has no restore button. The operator can restore an item with a SQL statement from the operator guide.
- It installs on a phone's home screen.
- A one-time import of an existing inventory from a CSV file.

It isn't built for offline use or for access from outside the home network (see "Non-goals" in [DESIGN.md](DESIGN.md)).

## Running it

Depot runs as one container behind a reverse proxy that terminates TLS, with its data in a Postgres 17 database. All its state is in that one database. So one database backup covers everything. Making that backup is the operator's job. The setup steps are in the operator guide, [deploy/README.md](deploy/README.md).

## Development

You need Go at the version in `go.mod`, Docker for a throwaway Postgres, and Node with npm for the frontend checks. Building needs no Node: esbuild runs as a Go tool.

- `make dev` runs Depot on http://localhost:8080 with a throwaway database and made-up items, and prints a link that registers a passkey.
- `make test` runs the checks that CI runs: the frontend type checks and unit tests, `go vet`, and the Go tests against a throwaway Postgres.
- `make e2e` runs the browser test against the Docker image and the compose files. It needs Docker with the compose plugin, curl and the network. `make test` and CI don't run it.
- `make build` builds the `depot` binary with its web page.

The packages and the rules between them are in [DESIGN.md](DESIGN.md).

The C++ prototype that used to live in this repository stays in the git history.

Depot is licensed under the GPL-3.0 (see [LICENSE](LICENSE)).

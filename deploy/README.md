# Running Depot

Depot runs as one container behind a reverse proxy that terminates TLS. All its data is in a Postgres database on another server, so the container keeps no state and has no volume. Run the `docker compose` commands in this guide from this `deploy` folder.

## What you need

- Docker with the compose plugin.
- Postgres 17, reachable from the Docker host over the network.
- A reverse proxy with a TLS certificate for Depot's hostname. `traefik/depot.yml` is an example for Traefik.

## The database

Create a role for Depot and a database that this role owns. Since PostgreSQL 15, only the owner may create tables in the `public` schema. Depot creates its tables and the `pg_trgm` extension itself when it starts. `pg_trgm` is a trusted extension, so the owner may create it.

Write the database URL as one line into the file `depot_db` in this folder, for example with an editor:

```
postgres://depot:PASSWORD@db.example.org:5432/depot?sslmode=verify-full&sslrootcert=/run/secrets/depot_db_ca
```

Percent-encode special characters in the user name, the password and the query values, for example `%40` for `@`. Depot refuses a URL with any other `@` than the one before the host.

Depot runs as the user 65532, so the file must belong to it:

```
sudo chown 65532:65532 depot_db
sudo chmod 400 depot_db
```

The settings in the URL choose the encryption. `sslmode=verify-full` encrypts the connection and checks the server's certificate and name. It needs the CA certificate:

- Put the CA certificate into the file `depot_db_ca`, and name it in the URL with `sslrootcert=/run/secrets/depot_db_ca`.
- If the server wants a client certificate, put it into `depot_db_cert` and its key into `depot_db_key`, and add `sslcert=/run/secrets/depot_db_cert&sslkey=/run/secrets/depot_db_key` to the URL.
- Give these files the same owner and mode as `depot_db`.
- Select the matching compose files in `.env` (see below): `compose.tls.yaml` for the CA certificate, and `compose.client-cert.yaml` as well for the client certificate.

Git and the Docker build ignore all these files.

## Settings

Write the settings into the file `.env` in this folder:

```
DEPOT_PUBLIC_URL=https://depot.example.org
DEPOT_BIND=192.0.2.10
DEPOT_TRUSTED_PROXIES=192.0.2.1/32
# DEPOT_PORT=8080
# DEPOT_TITLE=Depot
# DEPOT_MAX_PHOTO_BYTES=8388608
# COMPOSE_FILE=compose.yaml:compose.tls.yaml:compose.client-cert.yaml
```

- `DEPOT_PUBLIC_URL` is the address people open. It must use https.
- `DEPOT_BIND` is the address of the Docker host where the proxy reaches Depot, and `DEPOT_PORT` its port. Compose publishes the port on this address only, because Docker's published ports bypass the host firewall.
- `DEPOT_TRUSTED_PROXIES` lists the addresses of your proxy, as CIDRs. Depot believes the forwarded headers only from these addresses.
- `DEPOT_TITLE` is the name shown in the app and on the home screen.
- `DEPOT_MAX_PHOTO_BYTES` is the largest photo upload in bytes.
- `COMPOSE_FILE` selects the certificate files from the previous section. Every `docker compose` command then uses them.

## Starting

```
docker compose up -d --build
curl -fsS http://192.0.2.10:8080/readyz
```

`/readyz` answers once Depot reaches its database. If Depot doesn't start, `docker compose logs depot` says why.

## The proxy

Any proxy works if it does three things:

- It sets `X-Forwarded-For` and `X-Forwarded-Proto`.
- It connects to Depot from an address in `DEPOT_TRUSTED_PROXIES`.
- It accepts request bodies a little larger than `DEPOT_MAX_PHOTO_BYTES`.

Depot's request log shows the address it sees for each request: `docker compose logs depot`. Use the address of your proxy's requests. A proxy on the same host may appear as the address of a Docker network gateway.

## The first device

**Choose the final hostname before the first enrollment.** Passkeys are bound to the hostname in `DEPOT_PUBLIC_URL`. If the hostname changes later, every passkey stops working, and every device must enroll again.

Create an enrollment link for a person:

```
docker compose exec depot /depot admin enroll --name Ada
```

Open the link on that person's phone within 15 minutes, and create a passkey there. The link works once. To add another device of the same person, open the menu in the app on a signed-in device and choose "Add another device". For another person, run the command again with their name.

## Importing an inventory

The import loads an existing inventory once, into a database without items. The CSV format is described in the "Import" section of `DESIGN.md`. First check the file:

```
docker compose exec -T depot /depot admin import --dry-run - < inventory.csv
```

The check prints every problem with its line numbers, or the number of items and the values it would create. When it shows no problems, import the file:

```
docker compose exec -T depot /depot admin import - < inventory.csv
```

## Restoring a deleted item

The app has no button to restore a deleted item. A deleted item stays in the database with a mark, and these statements clear the mark. Run them with `psql` as Depot's role, for example on the database server. The Depot image has no `psql`.

A deleted item answers "not found" in the app, so find its id first.

Find deleted items:

```sql
SELECT id, number, left(contents, 60) AS contents, deleted_at
FROM items WHERE deleted_at IS NOT NULL ORDER BY deleted_at DESC;
```

Restore a deleted item:

```sql
UPDATE items SET deleted_at = NULL, deleted_by = NULL, version = version + 1
WHERE id = 42 AND deleted_at IS NOT NULL;
```

Replace 42 with the item's id. "UPDATE 1" means the item is back, with the photos it had when it was deleted. "UPDATE 0" means no deleted item has that id. If a new box took the item's number meanwhile, the statement fails with a unique violation. Give that box another number in the app first, then run the statement again.

## Moving the database

1. Stop Depot, so no change comes after the dump: `docker compose stop`.
2. On the old database server, dump the database: `pg_dump -Fc -d depot -f depot.dump`. The dump holds the whole inventory with its photos, so keep it as safe as the database.
3. On the new database server, create the role and a database that it owns, as in "The database".
4. Restore the dump there as that role: `pg_restore --no-owner -U depot -d depot depot.dump`.
5. Write the new URL into `depot_db` with `sudoedit depot_db`, which keeps the file's owner and mode. Then start Depot: `docker compose up -d`.

## Upgrading and backups

To upgrade, back up the database, then run `git pull` and `docker compose up -d --build`. Depot updates its tables when it starts, and an older version refuses to run on them afterwards. Depot stores its data as plain text in Postgres, so protecting the database server and making its backups are the operator's job.

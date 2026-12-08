# Depot — Design

Depot is a self-hosted web app for a household's stored things: numbered boxes in a garage, an attic or closets, and things that don't fit in a box (tires, framed pictures, luggage). Each box has a number written on it. Depot records what is inside each box, where it is, whose it is, and photos of it. A search box finds the box that holds something, even when the query has a typo or uses Turkish letters differently.

Depot replaces the C++ prototype that used to live in this repository (see "Removing the C++ prototype").

## Goals

- Anyone in the household finds the box that holds something in a few seconds, from a phone or a computer.
- Adding or changing a box, with photos, takes a minute on a phone.
- People who are not technical use it without help: simple by default, details on tap.
- Nothing the household can't recreate lives outside one Postgres database, so one database backup covers everything.
- Trivial to run: one Go binary in one container, configured through environment variables.

## Non-goals (v1)

- Offline use. Depot assumes Wi-Fi wherever the boxes are.
- Access from outside the home network. Depot runs behind the home network's reverse proxy.
- Separate records for each thing inside a box. A box's contents are free text.
- Marking an item as "taken out", and a trash page that lists deleted items and restores them. Both are in BACKLOG.md. Deleted items stay in the database (R37), and the operator guide shows how to restore one.
- QR stickers. They come after v1 (BACKLOG.md), and v1 prepares for them (R35).
- Usage statistics, such as a score for how often a box is looked up.
- A CSV export, and a command-line or native client for everyday use. The web app installs on a phone's home screen.
- Renaming a category, owner, tag or location across all items at once.
- Backups. Depot keeps all its state in Postgres; backing up that database is the operator's job.

## Requirements inventory

Sources: **[N]** the original design note (2025), **[H]** the design sessions of the C++ prototype (2026), **[O]** the owner's decisions for this design (2026-12), **[L]** facts about the deployment environment, **[S]** a sibling app by the same author, whose stack, sign-in and structure Depot reuses, **[D]** derived from the priorities of correctness, then performance.

| # | Requirement | Source | How the design meets it |
|---|---|---|---|
| R1 | An item is a box or a free-standing thing. Code says "item". | N, H | One `items` table. A box has a number; a free-standing thing has none. |
| R2 | A box number identifies a box. It is optional and unique when present. | N, H | `number integer NULL`, unique among items that are not deleted (a partial unique index). Integers, because the labels are numbers. |
| R3 | A box's contents are free text, not separate records. | N, O | `contents text`. |
| R4 | One category per item, picked from the existing ones or new. | N | `category text NULL`; the form suggests existing values. Optional, because items without one exist. |
| R5 | Many tags per item. | N | `tags text[]`. |
| R6 | A location per item; there are several places. | N, O | `location text NULL`; the form suggests existing values. |
| R7 | Owners per item: people or "home"; several per item. | O | `owners text[]`. |
| R8 | Photos of items, e.g. of a box's inside; a photo helps recognize a free-standing thing. | N, O | `photos` and `photo_data` tables (see Photos). |
| R9 | Look up an item by what's in it. | N | Fuzzy search over all fields (see Search). |
| R10 | Look up a category. | N | Category filter. |
| R11 | Look up a tag. | N | Tag filter. |
| R12 | Add an item. | N | Add form; a new box gets the next free number as a suggestion. |
| R13 | Update an item by its internal id, changing only the fields sent. | N, H | `PATCH /api/items/{id}` with defined `null` and missing-field rules. |
| R14 | Browse all items with their contents. | N | The home screen lists all items, filterable. |
| R15 | Fuzzy search that handles Turkish letters and typos and finds words inside long descriptions. | H, O | Folding in Go, then pg_trgm word similarity with threshold 0.4 (see Search). |
| R16 | A clear ranking of results. | H | Exact box number, then score, then box number. This replaces the prototype's boost for matches at the start of the contents, which made up for comparing against the whole text; word similarity already gives a whole-word match the top score. |
| R17 | Search as you type, with small result entries. | H | The page searches after a short pause and drops stale replies; list entries carry an excerpt, not the full contents (see Search). |
| R18 | Deleting is idempotent in the store; database errors are never swallowed. | H | The store reports deleted, not found (also for an item deleted before) or conflict; errors return 500 and are logged. |
| R19 | Precise timestamps; friendly display. | H | `timestamptz`; the page shows relative times ("3 days ago"). |
| R20 | A modular monolith with enforced boundaries. | H | Go packages with import rules checked by a test. |
| R21 | Several household members, each with their own sign-in; everyone sees and edits everything. | O | Passkey accounts (see Auth). |
| R22 | Each item shows who changed it last, and when. | O | `updated_by`, `updated_at`. |
| R23 | Simple, pleasant UI on phones and computers; Android Chrome first. | O, L | See Frontend. |
| R24 | Installable on the home screen. | O | Web app manifest with icons. |
| R25 | The household's look: "dusk" colours, subtle hints, no game HUD, snappy interactions; plus a light version that follows the device setting. | O, L | See Frontend; both palettes meet WCAG AA. |
| R26 | English interface; Turkish text anywhere, stored as typed. | O | UTF-8 throughout; values keep their spelling; search folds Turkish letters. |
| R27 | Photos shrunk to at most 2048 px. | O | The browser shrinks them; the server checks. |
| R28 | Postgres on the household's central data server, reached over the network. The app container keeps no state. | O, L | Postgres 17, one connection URL; photos in the database. |
| R29 | The connection to the database can be encrypted and can verify the server, with client certificates if the operator wants them. | H, L | The connection URL carries TLS settings; certificate files are mounted as secrets (see Database). |
| R30 | A display name chosen by each installation. | O | `DEPOT_TITLE`. |
| R31 | One fixed hostname behind a TLS proxy; passkeys are bound to it. | L | `DEPOT_PUBLIC_URL`; trusted proxies; the operator guide warns that the hostname is final before the first enrollment. |
| R32 | A one-time import of an existing inventory. | O | `depot admin import` reads a CSV from a file or standard input (see Import). |
| R33 | Household data never goes to outside services. | O | No CDNs, no telemetry, fonts served by Depot; tests use made-up data. |
| R34 | Security on the level of the sibling app. | S | See Security and Auth. |
| R35 | Every item has a permanent page address, for QR stickers later. | O | `/items/{id}`; ids are never reused; a signed-out visit returns to the item after sign-in. |
| R36 | Two people editing or deleting the same item never lose a change silently. | D | A version check on every update and delete, and a field-by-field merge in the form (see Concurrent edits). |
| R37 | Deleting an item or a photo sets a deletion mark and keeps the data; the app asks for confirmation first. | O | `deleted_at` and `deleted_by` on items and photos; every read and update goes through views that leave marked rows out (see Deleting). |
| R38 | The C++ prototype is removed; the repository keeps its history. | O | See Removing the C++ prototype. |

## Architecture

```
browser (installed web app) ──HTTPS──▶ reverse proxy (TLS) ──HTTP──▶ depot serve ──TCP 5432, TLS──▶ Postgres (data server)
```

A single Go binary, `depot`:

```
depot serve                                  # HTTP server with the embedded web UI
depot admin enroll --name NAME               # one-time link that registers a passkey; creates the user if new
depot admin passkey list | delete <id>       # lost device: remove a passkey and its sessions
depot admin sessions revoke                  # sign out every device
depot admin import [--dry-run] <file.csv|->  # one-time import into a database without items; "-" reads standard input
```

### Stack

- Go standard library `net/http`, `github.com/jackc/pgx/v5` (pure Go), `go-webauthn/webauthn`, `golang.org/x/text` (Unicode normalization), `golang.org/x/image/draw` (thumbnails), `pgregory.net/rapid` (property tests).
- Postgres 17 with the `pg_trgm` extension.
- Frontend: vanilla TypeScript bundled with esbuild (run as a Go tool, so building needs no Node) and embedded with `embed.FS`. No framework. Node runs only the type checks and the frontend unit tests.

### Packages and import rules

| package | role | may depend on |
|---|---|---|
| `internal/fold` | text folding, value normalization and value keys; pure functions | nothing |
| `internal/photos` | JPEG checks and thumbnails; bytes in, bytes out | nothing |
| `internal/items` | item rules, validation, excerpts, the service; defines the `Store` interface | `fold`, `clock` |
| `internal/auth` | passkeys, enrollments, sessions (from the sibling app); defines its repository interface | `fold`, `clock` |
| `internal/importcsv` | parses the import CSV into item inputs | `items` |
| `internal/store` | Postgres: migrations, queries; implements the interfaces of `items` and `auth` | `items`, `auth`, `fold`, `clock` |
| `internal/store/storetest` | gives each test its own database, copied from a migrated template; imported only by tests | `store` |
| `internal/server` | HTTP handlers and middleware | `items`, `auth`, `photos`, `config`, `web` |
| `internal/admin` | the admin commands | `items`, `auth`, `importcsv` |
| `internal/config`, `internal/clock`, `web` | configuration, time, embedded files | nothing |
| `deploy` | the deployment files; its tests check them against the code and run the operator guide's SQL | nothing |
| `cmd/depot` | wires everything together | everything |

Each package's non-test code imports only the Depot packages of its row. Outside Depot, two limits apply: `items`, `auth`, `fold` and `photos` don't import `net/http`, and only `store` and its test helper `storetest` import `database/sql` or `pgx`. So `server` and `admin` reach the database only through `items` and `auth`. A test in `internal/archtest` checks the direct imports of each package's non-test code against these rules, and checks that a rule which stops working fails that test.

## Data model

| table | columns |
|---|---|
| `users` | id, name (stored like a list value, see Value rules; never empty), name_key (the name's value key, unique, so names are unique without regard to case), webauthn_handle, created_at |
| `passkeys` | id (credential id), user_id, credential (JSON), label, created_at, last_used_at |
| `sessions` | id (SHA-256 of the token), user_id, passkey_id, created_at, expires_at, user_agent |
| `enrollments` | id (SHA-256 of the token), user_id, created_at, expires_at, used_at |
| `audit_log` | id, ts, user_id, event, ip (sign-ins, enrollments, revocations) |
| `items` | id (bigserial), number (integer, NULL, 0–999999, unique among items that are not deleted), contents (text), category (text, NULL), owners (text[]), tags (text[]), location (text, NULL), search_text (text), version (integer), created_at, created_by (NULL), updated_at, updated_by (NULL), deleted_at (NULL), deleted_by (NULL) |
| `photos` | id (bigserial), item_id, width, height, bytes, created_at, created_by, deleted_at (NULL), deleted_by (NULL) |
| `photo_data` | photo_id, full_jpeg (bytea), thumb_jpeg (bytea) |
| `schema_migrations` | version, applied_at |

- Views: `live_items` (items with `deleted_at` NULL) and `live_photos` (photos with `deleted_at` NULL whose item is in `live_items`).
- Indexes: GIN trigram on `items.search_text`; GIN on `owners` and `tags`; B-tree on `category`, `location`, `photos(item_id, id)`; unique on `number` where `deleted_at` is NULL.
- `created_by` and `updated_by` are NULL for imported items; the page shows "imported".
- `photo_data` keeps the bytes apart from `photos`, so listing items never reads them. Both bytea columns use storage `EXTERNAL`: JPEG is already compressed, so Postgres skips trying again.
- Ids are never reused, so `/items/{id}` and photo addresses stay valid for an item's lifetime.
- A background task in `depot serve` deletes expired sessions, used or expired enrollments, and audit rows older than 90 days, once an hour. Nothing removes items or photos.

### Value rules

- **Text input** everywhere: valid UTF-8, otherwise 400; then Unicode NFC. The check runs on the raw request body before JSON decoding (Go's decoder would silently replace invalid bytes) and on every query parameter of an API route (Postgres would reject an invalid one with an error, which would become a 500). Pages, static files and health checks read no query parameters, so they accept any query. Control characters other than tab and newline are rejected with 400; CRLF becomes LF.
- **Request shape:** a JSON body is one object. An escaped lone UTF-16 surrogate (`\ud800` to `\udfff` without its pair), a repeated key and an unknown key are refused with 400. On an API route, an unknown or repeated query parameter is refused with 400 too. A version is a whole number from 1 to 2147483647.
- **List values** (owners, tags, category, location) are stored as typed: trimmed, inner whitespace collapsed to one space, at most 60 characters, no tab, newline or `;` (the import format's list separator). An empty value means "none".
- **Same value:** two list values are the same when their keys are equal. The key replaces ı and İ with i, lowercases, and then replaces ς with σ. So "Iğdır", "ığdır" and "IĞDIR" are the same place, "İzmir" and "Izmir" too, and so are "Garage" and "garage", while "çocuk" and "cocuk" stay different. The server (Go) and the form (TypeScript) compute the same key: Go lowercases letter by letter, while JavaScript also applies two special rules (İ becomes "i" plus a combining dot, and a final Σ becomes ς), and the two replacements remove exactly those differences. Both are tested against one shared table of cases, including "İzmir" and "ΟΔΟΣ".
  - Within one item, owners and tags are kept unique by key (the first spelling wins), at most 20 each, sorted by key.
  - When a typed value has the key of an existing value, the form offers the existing spelling, so the household keeps one spelling per value.
  - Filters and `/api/values` use the stored spellings. Trade-off: if someone ignores the suggestion, two spellings of one value can exist, and each appears as its own filter value.
- **Contents:** trailing whitespace trimmed, line breaks kept, at most 20,000 characters. Stored as typed, in any language.
- **Number:** an integer from 0 to 999999, or none. An item without a number needs non-empty contents, so it can be told apart.
- The next free number is the largest number of an item that is not deleted, plus one (0 when there is none). When the largest number is 999999, there is no suggestion.

## Search

### Folding

`fold` turns text into lowercase ASCII words, so search doesn't depend on the database's locale:

1. Lowercase (Go's `strings.ToLower`): İ and I become i; Æ, Ł, ẞ become æ, ł, ß.
2. Unicode NFD, then drop combining marks. This turns ç, ğ, ö, ş, ü into c, g, o, s, u.
3. Map letters without a decomposition: ı → i, ß → ss, æ → ae, œ → oe, ø → o, ł → l, đ → d.
4. Every character other than a–z and 0–9 becomes a space; spaces are collapsed and trimmed.

So "ISTANBUL", "İstanbul" and "istanbul" become "istanbul", and "ŁÓDŹ" becomes "lodz". Letters of other scripts (Greek, Cyrillic, CJK) become spaces, so they are not searchable; a test pins this limitation. Property tests check that `fold` is idempotent, that its output holds only a–z, 0–9 and single spaces, and that `fold(strings.ToUpper(s)) == fold(s)` for strings over ASCII letters, the Turkish letters and the letters of step 3.

### Matching and ranking

- `items.search_text` is `fold` of the number, owners, category, tags, location and contents, joined by spaces. The store computes it from the item's own fields in the same statement that writes them; no other code writes it. A property test checks after random operations, deletes included, that every row's `search_text` equals `fold` of its fields, deleted rows too.
- **Empty query:** a query that is empty after trimming means browsing (see below).
- **Number lookup:** a query that is one integer, optionally after "box" (in any case) or "#" (for example "42", "Box 42", "#42", "007"), puts the item with that number first, if it exists, followed by the fuzzy matches of the number's digits.
- **Words:** any other query is folded and split into words. A query that folds to no words (for example "!!!") is refused with 400 and a message, not answered with an empty list. More than 8 words are refused the same way.
- **Length:** a query longer than 200 characters after its whitespace is trimmed and collapsed, number lookups included, is refused the same way, so the work of a search per item stays bounded.
- Every word must match: `word <% search_text`, with `pg_trgm.word_similarity_threshold` set to 0.4 for the query's transaction. Postgres answers this from the GIN trigram index, also for several words.
- **Order:** the number lookup's item first; then the sum of `word_similarity(word, search_text)` over the words, highest first; then number ascending, items without a number last; then id.
- A search returns at most 100 items. When more match, the response says so, and the page shows "Showing the best 100 matches. Add a word to narrow it down."
- Filters (owner, category, tag, location; exact stored values) combine with each other and with the search.
- Browsing lists items by number, items without a number last, with cursor pagination, 50 per page.
- **Excerpts:** a list entry carries at most 300 characters of the contents, cut at word boundaries. For a search, the excerpt starts three words before the first word of the contents with a folded part that starts with a folded query word. It starts later when that word wouldn't fit otherwise, and a word longer than the excerpt is cut. When no word matches, it starts at the beginning. The item page loads the full contents.
- **As you type:** the page searches 180 ms after the last keystroke, cancels the previous request (`AbortController`), and ignores any reply that doesn't belong to the current input.

Measured on Postgres 17.12 with folded text. Each line becomes a test:

| query | text | score | found at 0.4 |
|---|---|---|---|
| santa | lantern santa hat wreath lights | 1.00 | yes (the C++ prototype missed this: it compared the query with the whole text) |
| cocuk | çocuk kıyafetleri (folded: cocuk kiyafetleri) | 1.00 | yes |
| kazak | kazaklar ve atkilar | 0.83 | yes |
| christms / chrismas / decroations / chirstmas | christmas decorations | 0.78 / 0.58 / 0.50 / 0.43 | yes |
| blnaket | quilts blankets | 0.25 | no (a known limit of trigrams) |
| 42 | box 42 … / box 142 … | 1.00 / 0.33 | yes / no |
| 007 | box 7 … | 0.00 | found by the number lookup, not by the score |
| lamp | lantern santa hat | 0.40 | yes (an extra hit, ranked below exact matches) |

Postgres's default threshold, 0.6, would miss "chrismas", "decroations" and "chirstmas". With a household-sized inventory, finding the box matters more than a few extra hits at the end of the list.

## Photos

- **In the browser:** the user picks one or more photos, or takes one with the camera. For each, the page decodes it with `createImageBitmap` (EXIF orientation applied), scales it so its longer side is at most 2048 px (never larger), and encodes a JPEG at quality 0.85 on a canvas. The re-encoding also drops EXIF metadata such as the GPS location. Photos upload one after another, with progress. A photo the browser can't decode is skipped with the message "This photo can't be read. Try another one."
- **On the server:** the body is at most `DEPOT_MAX_PHOTO_BYTES` (8 MiB by default). The server checks the JPEG signature, reads the dimensions before decoding (each side from 1 to 2048 px), decodes the image, and makes a thumbnail with a longer side of at most 512 px (JPEG quality 80). It refuses a JPEG with 400 when an EXIF orientation in it is other than 1, or when its EXIF block can't be read: browsers turn the full photo by that tag, but Go's JPEG decoder ignores it, so the thumbnail would show the photo another way up. The page's own photos carry no EXIF. In one transaction it inserts the `photos` row and the `photo_data` row, increments the item's version, and sets its `updated_at` and `updated_by`. The response carries the new version; so does the response to deleting a photo. An upload to a deleted item answers 404 and stores nothing. At most 2 uploads are read and processed at the same time; another waits at most 30 seconds, then answers 503 `busy`. An upload may take 5 minutes, longer than other requests.
- **In a new item:** the item has no id until its first save, so photos picked in the add form upload right after that save. A failed upload shows a message with a retry; the item stays saved.
- **Photo changes are immediate:** adding or deleting a photo takes effect at once, also inside the edit form. Deleting a photo asks "Delete this photo?" The form says that photo changes are saved at once, and Cancel discards only the other fields.
- **Serving:** `GET /media/{id}.jpg` and `GET /media/{id}.thumb.jpg`, for signed-in users only, with `Cache-Control: private, max-age=31536000, immutable`. A photo's bytes never change, so phones keep them cached. A deleted photo answers 404.
- The first photo (the lowest id) is the item's cover in lists.

## Deleting

- **Deleting an item** sets its `deleted_at` and `deleted_by` and raises its version. The row, its photos and their bytes stay in the database.
- **Deleting a photo** sets the photo's `deleted_at` and `deleted_by`, and raises the item's version, `updated_at` and `updated_by`, like any change. The bytes stay.
- **Every read and write leaves deleted rows out:** the item page, the list, the search, `/api/values`, the next free number, `/media`, updates and photo changes. A photo counts as deleted when its own mark or its item's mark is set; only the view `live_photos` states that rule. The store reads and updates items and photos only through the views `live_items` and `live_photos`, so no statement has to repeat the rule:
  - Updates and deletes run `UPDATE live_items …` and `UPDATE live_photos …`. Postgres updates through both views. They have no CHECK OPTION, because deleting moves a row out of its view.
  - A new item is inserted into `items`. A new photo is inserted into `photos` and `photo_data` in the same transaction as the `UPDATE live_items` that raises its item's version.
  - When any statement of a write matches no row, the transaction rolls back. The answer is 404 when the item or photo doesn't exist or is deleted, and 409 when the item is live but its version differs.
  - The import's check for existing items reads `live_items` too.
  - `photo_data` is read only joined with `live_photos`.
- A deleted item and a deleted photo answer 404, like ids that never existed.
- **A deleted box's number is free again:** the unique index covers only items that are not deleted, so a new box can take number 42 after box 42 was deleted.
- **Restoring** has no button in v1. The operator guide gives the SQL statement that clears the mark and raises the version: `UPDATE items SET deleted_at = NULL, deleted_by = NULL, version = version + 1 WHERE id = … AND deleted_at IS NOT NULL`. "UPDATE 1" means the item is restored; "UPDATE 0" means no deleted item has that id. Restoring an item brings back its photos as they were when it was deleted. If a new box took the number meanwhile, the unique index refuses the statement; the guide says to give that box another number in the app first. The statement never changes the number or any other field, so `search_text` stays equal to `fold` of the fields.
- The mark applies to items and photos only. Removing a passkey and the hourly pruning of sessions, enrollments and audit rows still remove rows: they hold no household data, and a removed passkey must never sign in again.

## Concurrent edits

- Each item has a `version`, which starts at 1 and grows by one on every change: an update, an added photo, a deleted photo or deleting the item.
- `PATCH` and `DELETE` must send the version the user saw. The statement runs `... WHERE id = $1 AND version = $2`. When no row matches, the server answers 404 if the item doesn't exist or is deleted, and otherwise 409 with the code `version_conflict` and the current item.
- **The form's own photo changes:** the form keeps the version it loaded. After it adds or deletes a photo, it adopts the returned version only when that is exactly one more than its own. Every change raises the version by exactly one and the form uploads photos one after another, so "one more" means no one else changed the item in between. Otherwise the form keeps its version, and the next save conflicts and goes through the merge. Without this rule, a form could adopt a version that already includes someone else's edit and overwrite that edit without a conflict.
- On a conflicting save, the form merges field by field, with three inputs: the values it loaded (base), the user's values (mine) and the current values (theirs):
  - number, category, location: if only one side changed the field, that side's value wins. If both changed it to different values, the form shows both and the user picks one.
  - contents: if only one side changed it, that side's text wins. If both changed it, the form puts the user's text in the editable field and shows the other text beside it to copy from, so neither text is lost.
  - owners and tags (sets, by key): theirs, plus what the user added, minus what the user removed. Sets never need a choice.
  - When no field needs a choice, the form saves the merged values with the new version at once and says "Saved. This item had changed meanwhile (by NAME); both changes are kept."
  - After a merge, the current values it merged against become the new base, and the merged values become "mine". So if the merged save conflicts again, the next merge compares against what the user has already seen and can't undo a third person's change.
- When a save or a photo upload answers 404, the form says "This item was deleted meanwhile. Your changes were not saved." and stays open with the typed values, so they can be copied.
- A conflicting delete shows the current item and asks again, so the confirmation ("Delete box 42 and its 3 photos?") always matches what gets deleted.
- Unit tests cover the merge (each field alone, both sides, the set rules, the case that needs no choice, two merges in a row), the version rule after the form's own photo change (exactly one more: adopted; more than one: kept), and the answer to a 404 (the message, and the typed values kept).

## HTTP API

```
GET    /api/items?q=&owner=&category=&tag=&location=&after=&limit=   browse (cursor) or search (top 100)
GET    /api/items/{id}                     one item with its full contents, photos and version
POST   /api/items                          create (JSON)
PATCH  /api/items/{id}                     change the fields sent; needs "version"
DELETE /api/items/{id}?version=N           204; 404 when it doesn't exist or is deleted; 409 on a version conflict
POST   /api/items/{id}/photos              multipart, one part "photo" (image/jpeg)
DELETE /api/photos/{id}                    200 with the item's new version; 404 when the photo or its item doesn't exist or is deleted
GET    /media/{id}.jpg   /media/{id}.thumb.jpg
GET    /api/values                         owners, categories, tags and locations in use, with counts
GET    /api/next-number                    {"number": N}; null when the largest number is 999999
GET    /api/me                             the signed-in user's name and the installation's title
POST   /api/enrollments                    one-time link for another device of the signed-in user
POST   /auth/webauthn/{register,login}/{begin,finish}
POST   /auth/logout
GET    /healthz   /readyz
GET    /manifest.webmanifest               built from DEPOT_TITLE
GET    /app.js  /style.css  /favicon.svg  /fonts/{name}  /icons/{name}   the page's files
```

- **The page's files** and the manifest are public, so the sign-in page can load. The server reads them once at startup and sends each with an ETag; all but the fonts are `no-cache`, so a browser revalidates them and gets 304 when nothing changed. Fonts are cached for a year (`immutable`); a changed font gets a new file name. The server fills the title into `index.html` (`<title>` and `<meta name="application-name">`), so the tab, the installed app and the sign-in page show it before the script runs.
- A list entry carries id, number, excerpt, category, owners, tags, location, cover photo id, photo count, updated_at and updated_by.
- **PATCH fields:** a field missing from the body stays unchanged. `null` clears `number`, `category` or `location`. `owners` and `tags` take the full new list. Tests cover missing, `null` and a value for each field.
- **Errors** are JSON with a `code`: `version_conflict` (409, with the current item), `number_taken` (409, with the id of the item that has the number), `invalid` (400, with the field and the reason), `not_found` (404). The other failures have codes too: `unauthorized` (401), `forbidden` (403, a missing or wrong `Origin`), `too_large` (413, a request body over its limit; on the photo upload route a photo over its limit is `invalid` on `photo`), `misdirected` (421), `rate_limited` (429, with `Retry-After`), `passkey_exists` (409), `busy` (503: too many sign-ins in progress, or too many photo uploads at once) and `internal` (500). JSON answers carry `Cache-Control: no-store`.
- **Work per request:** a search scores and sorts every matching row, and a filtered list sorts every row that passes the filters; `/api/values` counts over all items. That is linear in the number of items, which is fine for a household (thousands of items at most). Responses are bounded by the page size and the excerpt length.

## Auth

Copied from the sibling app and extended to several users:

- **Passkeys** (WebAuthn, discoverable credentials, user verification required for registration and sign-in). A sign-in sets a session cookie: `HttpOnly; Secure; SameSite=Strict`, valid 30 days.
- **Enrollment:** `depot admin enroll --name NAME` creates the user if the name is new and prints a one-time link with a 15-minute lifetime. A signed-in user can make the same link for another device of their own.
- **Revocation:** `depot admin passkey delete` removes a passkey and its sessions; `depot admin sessions revoke` signs out every device.
- **Pages without a session:** the server serves the page itself for every page address without a session; only `/api/*`, `/media/*` and `/auth/logout` require one. The page addresses are `/`, `/items/new`, `/items/{id}`, `/items/{id}/edit` and `/enroll`; the sign-in page has no address of its own. Page addresses accept any query parameters, so a link such as `/items/42?from=qr` works. A signed-out visit shows the sign-in page and then goes to the address it came from. The page resolves that return address with `new URL(address, location.origin)` and follows it only when the result's origin equals `location.origin`, going to its path, query and fragment; otherwise it goes to `/`. A prefix check is not enough: browsers read `\` as `/` and drop tabs and newlines, so `/\evil.example/x` would leave Depot. Tests include that address and one with a tab after the first `/`.

## Frontend

- **Home:** the title, a search box, and filter chips for owner, category, location and tag (a tap shows the values with counts). Results are cards: cover thumbnail, box number (or "no number"), category, location, owners, and the excerpt. On phones, a round "+" button adds an item. The page keeps the search text and the filters in its own address (`/?q=lamp&owner=Ada`), so Back from an item shows the same list.
- **Item page** (`/items/{id}`): the number, the photos (a tap opens a full-screen viewer with swipe), the contents, chips for owners, tags, category and location, "Changed by NAME, 3 days ago", and an Edit button.
- **Add and edit form:** number (with the next free number suggested, and a switch for "no number: a free-standing thing"), contents (a text area that grows), category and location (text with suggestions from existing values), owners and tags (chip inputs with suggestions), photos (add, delete). Save and Cancel. Edit also offers Delete, which asks "Delete box 42 and its 3 photos?" Leaving a form with unsaved changes asks first. When the session ends while a form has unsaved changes, the form stays with its values and offers "Sign in with passkey" in place; Save and the photo buttons wait for that sign-in.
- **Sign-in page:** one "Sign in with passkey" button. **Enrollment page:** the device name and "Create passkey".
- **Menu:** "Add another device" and "Sign out".
- **Look:** Inter for headings, Geist for text, JetBrains Mono for labels and box numbers, all served by Depot under the SIL Open Font License, with the Latin and Latin Extended subsets (so ğ, ş, ı and İ use the same font). Corners of 14 px. Interactions take 140–220 ms. One slow light travels around the search box frame, the only nod to a game; it stops when the device asks for reduced motion. No HUD elements.
- **Palettes:** the device setting (`prefers-color-scheme`) picks one.

  | role | dark ("dusk") | light |
  |---|---|---|
  | background | #0d1422 | #f4f6fa |
  | surface / raised surface | #151e30 / #1b2539 | #ffffff / #e9edf4 |
  | decorative lines | #2b3954 | #c9d1de |
  | input borders | #61739a | #7d889d |
  | text / muted text | #e8ecf3 / #95a0b6 | #121a2b / #4b5670 |
  | accent / accent hover | #ff7a33 / #ffa06b | #b3460b / #9a3b07 |
  | cyan light | #55cfe8 | #0a6c86 |
  | text on accent buttons | #0d1422 | #ffffff |

  Every text colour reaches at least 4.5:1 on every background and surface of its palette, the text on accent buttons at least 4.5:1 on both accent colours, and input borders at least 3:1. Text sits only on these backgrounds, all opaque. A unit test checks these ratios from the stylesheet's tokens.
- **Ease of use:** touch targets of at least 44 px, input text of at least 16 px (so phones don't zoom), visible focus, labels on every field.
- The interface is in English. No live updates: a page loads fresh data when it opens.
- **Installing:** the manifest lets Chrome's menu add Depot to the home screen ("Add to home screen" or "Install app"). There is no service worker, because offline use is a non-goal; without one, Chrome may not show its automatic install banner.

## Import

`depot admin import [--dry-run] <file.csv|->` loads an existing inventory once. With `-` it reads standard input, so it works in the read-only container: `docker compose exec -T depot /depot admin import --dry-run - < inventory.csv`.

- UTF-8 CSV with the header `number,owners,category,tags,location,contents`. Owners and tags are separated by `;`. Empty cells mean "none". A number is written in decimal digits. A byte order mark at the start of the file is skipped. Invalid UTF-8 fails the import.
- Every row goes through the same rules as the API. If any row is invalid, two rows share a number, or the file spells one value two ways (two values with the same key but different spellings, such as "Garage" and "garage"), the command prints every problem with its line numbers and writes nothing. The problems are each row's first broken rule, every number that several rows share, and every value of one kind (owners, categories, tags or locations) spelled more than one way, also within one row. A CSV syntax error (a stray quote) stops the check at its line. Most data arrives through the import, and renaming a value across items is a non-goal, so the file must be clean first. Trade-off: two genuinely different words with one key (such as "kır" and "kir") are refused too; that is rare.
- One transaction: it locks the `items` table, refuses to continue when `live_items` has any row, and inserts every row. Deleted items don't block it: the unique index covers only items that are not deleted, so they can't conflict with imported numbers. A user adding an item through the web page at the same moment waits for the import, so the "no items" check stays true.
- `--dry-run` checks the file and prints what it would create: the number of items, and the owners, categories, tags and locations with counts. A dry run needs neither the configuration nor the database.
- A round-trip property test checks that writing items as CSV and parsing them back gives the same items.
- Converting an existing spreadsheet into this format is a one-time step outside this repository.

## Security

- **Proxy trust:** `DEPOT_TRUSTED_PROXIES` (CIDRs). `X-Forwarded-For` and `X-Forwarded-Proto` count only from these addresses. When `DEPOT_PUBLIC_URL` uses https, a request that reaches Depot over plain HTTP without a trusted proxy reporting https gets `421 Misdirected Request`. `/healthz` and `/readyz` are exempt, so a health check over plain HTTP works.
- **WebAuthn:** the RP ID and origin come from `DEPOT_PUBLIC_URL`.
- **CSP:** `default-src 'self'`, no inline script; images only from Depot itself.
- **Requests that change data:** need a matching `Origin` header and the SameSite=Strict cookie.
- **Limits:** rate limits on the auth endpoints; body size limits on every endpoint.
- **Logging:** never item contents, search queries or photo bytes. The request log has method, path without query, status, duration and client address.
- Depot stores data in plain text in Postgres. Protecting the data server and its backups is the operator's job.

## Configuration

```
DEPOT_PUBLIC_URL=https://depot.example.org        # required; https with a domain name (http://localhost for development)
DEPOT_DATABASE_URL_FILE=/run/secrets/depot_db     # required; a file with a postgres:// URL
DEPOT_TITLE=Depot                                 # the name shown in the app and the manifest
DEPOT_LISTEN=:8080
DEPOT_TRUSTED_PROXIES=192.0.2.1/32
DEPOT_MAX_PHOTO_BYTES=8388608
```

## Database

- **Connection:** the URL takes the standard Postgres settings. Special characters in the user name, the password and query values are percent-encoded (`%40` for `@`). Depot refuses a URL with an `@` other than the one that ends the user name and password. It doesn't show pgx's message for a URL that pgx refuses, because that message can quote the URL. When Depot can't read a certificate file that the URL names (`sslrootcert`, `sslcert` or `sslkey`), for example because it is missing or has the wrong owner, the error shows the file's path. The settings include `sslmode` (for example `verify-full`, which encrypts and verifies the server's certificate and name), `sslrootcert`, and `sslcert` with `sslkey` for a client certificate. The operator chooses them. The compose file mounts the certificate files the URL names as Docker secrets.
- **Privileges:** Depot's role must own its database. Since PostgreSQL 15, only the owner may create tables in the `public` schema. If the role can't create its tables, Depot stops with a message saying so.
- **Migrations:** at startup Depot applies its embedded migrations in order, inside a transaction that holds an advisory lock, so two starting instances can't race. It refuses a database whose schema is newer than the binary. The first migration runs `CREATE EXTENSION IF NOT EXISTS pg_trgm`; `pg_trgm` is a trusted extension, so the owner may create it.
- **Moving the database** to another server is a `pg_dump` and `pg_restore`, then a new `DEPOT_DATABASE_URL_FILE`.

## Deployment

- **Image:** one static binary on a distroless base, running as an unprivileged user. The container is read-only and has no volume: all state is in Postgres.
- **Compose file:** the Depot service, the database URL and any certificate files as Docker secrets, the published port bound to one address. That address (`DEPOT_BIND`) has no default, because Docker's published ports bypass the host firewall. Compose can't make a secret optional, so the CA certificate and a client certificate come through two override files, `compose.tls.yaml` and `compose.client-cert.yaml`, which `COMPOSE_FILE` in `.env` selects. `stop_grace_period` is 30 seconds, longer than the server's 20-second wait for requests in progress. A Traefik example and an operator guide (`deploy/README.md`) cover the proxy, the first enrollment, the import, restoring a deleted item and moving the database. The guide warns that the hostname in `DEPOT_PUBLIC_URL` must be final before the first enrollment, because passkeys are bound to it.
- **Requirements on the proxy:** set `X-Forwarded-For` and `X-Forwarded-Proto`; connect from a trusted address; accept bodies a little over `DEPOT_MAX_PHOTO_BYTES`.

## Development and tests

- `make test`: `go vet`, Go tests with the race detector, and the frontend type checks and unit tests. Before the Go tests it starts a throwaway `postgres:17.12` container (pinned by digest, data in tmpfs, bound to 127.0.0.1) and removes it afterwards. Every test gets its own database, created from a migrated template. Database tests fail, not skip, when no test database is configured.
- **Unit and property tests:** folding (the properties above and the Turkish cases), value rules and keys (idempotent; "Iğdır" and "ığdır" are one key; spellings kept), text input rules (NUL, control characters, CRLF, invalid UTF-8), item validation, the next free number, the number-lookup pattern, query limits (no words, more than 8 words, more than 200 characters), excerpts, the CSV round trip, thumbnails (sizes, and the same way up for wide and tall photos), JPEG checks (wrong format, too large, too many pixels, an EXIF orientation other than 1, an unreadable EXIF block), palette contrast.
- **Store tests on real Postgres:** create, update, delete, unique numbers, version conflicts (two updates with the same version: exactly one wins; an update and a delete with the same version: exactly one wins, a losing update gets not found and a losing delete gets a conflict with the current item; a delete with an old version fails), versions after photo changes, the search table above, filters, ranking, pagination, the import lock, and the `search_text` property.
- **Deletion tests on real Postgres:** a deleted item and a deleted photo stay in their tables with the mark and the user, and are missing from every read (item page, list, search, values, next free number, media, cover photo, photo count); deleting again answers not found; an update with the version from before the delete answers not found, not a conflict; adding a photo to a deleted item answers not found and leaves no photo row; deleting a photo of a deleted item answers not found and leaves its mark empty; a new box can take a deleted box's number; the import runs when every existing item is deleted.
- **Restore test:** it reads the lookup and the restore statement from `deploy/README.md` and runs them. The lookup lists only the deleted item. The item comes back with its photos, a photo deleted before the item stays deleted, a second run answers "UPDATE 0", a live item's version doesn't change, and a number that a new box took meanwhile makes the statement fail.
- **Deployment file tests:** the `DEPOT_` names in the deployment files, the settings compose passes, the image pins, the container's port and user, the stop grace period, the secrets, the commands in the guide, and the ignore files are checked against the code.
- **HTTP tests:** with `httptest` and the real store: sign-in required for `/api` and `/media` but not for pages, Origin check, the error codes, PATCH field rules, a raw body and a query parameter (`?owner=%FF`) with invalid UTF-8, photo upload (including a refused EXIF orientation) and caching headers, the version in photo responses, and 404 for a deleted item and photo (get, PATCH, DELETE, photo upload, photo delete, media).
- **Frontend unit tests:** the merge, the version rule after the form's own photo change, the search request handling (debounce, cancel, stale replies), value suggestions by key (the shared key table), the sign-in return path, photo scaling sizes, the answer to a 404 (the message, and the typed values kept).
- **Import tests:** every kind of problem in a file (invalid row, duplicate number, one value spelled two ways) is reported with its line numbers, and nothing is written.
- **Browser end-to-end test:** Playwright in a pinned container against the compose stack plus a throwaway Postgres, with a virtual passkey authenticator. Playwright shares the Depot container's network and opens http://localhost, because passkeys need a secure context. The test steps: enroll, add an item with a photo, find it with "cocuk", open its address while signed out and land on it after sign-in, edit it, merge a change from a second tab, delete it, and see that search no longer finds it. `make e2e` runs it; `make test` and CI don't, because it needs Docker with compose and the network. The runner adds a Postgres service with an override file, writes the URL file with the guide's owner and mode, and imports two made-up items with the guide's import command. Only two kinds of failed request are allowed, and each must occur: the 401 of `GET /api/me` while signed out, and the 409 in the merge step, when the first tab saves after the second tab saved its change.
- **CI:** GitHub Actions runs `make test` on every push and pull request.
- `make dev` runs Depot on http://localhost:8080 (bound to 127.0.0.1) with a throwaway Postgres: it imports the made-up items of `cmd/depot/testdata/dev-items.csv`, prints an enrollment link for the user "Dev", and serves until stopped. `make build` builds the binary with the page's bundle.

## Removing the C++ prototype

The rewrite deletes `backend/`, `tests/`, `scripts/`, `docs/tls-local-dev.md`, the `Makefile` and both workflows in `.github/workflows/`, and rewrites `README.md` and `.gitignore`. `LICENSE` (GPL-3.0) stays. The prototype stays in the git history.

## Delivery

One pull request with at most 10 commits, each building and passing its tests:

1. Add this design and BACKLOG.md, remove the C++ prototype, and replace the README with a short one that points to this design.
2. Folding, value rules, item rules, configuration, the package import-rule test (`internal/archtest`), the Makefile and CI.
3. The Postgres store: migrations, items and search.
4. Passkey sign-in, enrollment links and sessions.
5. Photo checks and thumbnails, and the photo store.
6. The HTTP API.
7. The admin commands, with the CSV import.
8. The web UI with its static files and manifest, and `depot serve`.
9. The image, compose file, operator guide with the restore test, and end-to-end test.
10. The full README.

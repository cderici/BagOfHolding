# Backlog

Work agreed for after the first version. Each entry says why it waits.

## QR stickers on boxes (wanted next)

Print a sheet of QR code stickers, one per box. Scanning a sticker with a phone camera opens that box's page in Depot. The first version prepares for this: every item has a permanent page address, `/items/{id}`, and ids are never reused. The owner will get sticker paper once the first version runs.

## "Taken out" mark (not now)

Mark an item as taken out of storage, with a short note, so a search shows that it is not in its place. Left out of the first version by the owner's decision.

## Trash page (not now)

A page that lists deleted items and restores them. The first version already keeps deleted items and photos in the database with a deletion mark, so this needs only the page and a restore action. Until then, the operator guide shows the SQL statement that restores an item. Left out of the first version by the owner's decision.

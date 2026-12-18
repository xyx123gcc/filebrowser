# Trash

File Browser keeps deleted files and directories in a server-managed trash instead
of removing them immediately. Items can be listed, restored to their original
location, permanently deleted, or emptied in bulk from the web interface.

## How it works

- Deleting a file or directory (`DELETE /api/resources/...`) moves it into the
trash directory and records metadata (owner, original path, size, deletion time,
expiration) in the Bolt database.
- The trash directory lives outside the user's scope, so users cannot browse or
tamper with it through the file API.
- If the trash directory is located inside the served root, it is hidden from
listings, search, recursive listings and all resource endpoints automatically.
- The payload is stored as `<trashPath>/u<userID>/<itemID>/data/<name>` with a
copy of the metadata in `meta.json` next to it, so files can still be recovered
manually if the database is lost.

## Configuration

| Flag | Default | Description |
| --- | --- | --- |
| `--disableTrash` | `false` | Disable the trash and permanently delete files instead (legacy behavior). |
| `--trashPath` | `<database directory>/trash` | Directory where deleted files are kept. |

The retention period is configured in **Settings -> Global Settings -> Trash ->
Trash retention (days)** (API: `settings.trash.retentionDays`, default `30`).
Set it to `0` to keep items until they are purged manually. Expired items are
purged by a background job at startup and once per hour.

`filebrowser config set` also accepts `--disableTrash` and `--trashPath`.

## API

All endpoints require an authenticated user with the delete permission.

| Endpoint | Description |
| --- | --- |
| `GET /api/trash?page=&pageSize=` | List the current user's trash. Admins may add `all=1` to list every user's items. |
| `POST /api/trash/restore` | Body: `{"ids": ["..."], "onConflict": "rename" \| "overwrite" \| "skip"}`. Returns per-item results. |
| `DELETE /api/trash/{id}` | Permanently delete one item. |
| `POST /api/trash/purge` | Body: `{"ids": ["..."]}`. Permanently delete several items. |
| `POST /api/trash/empty` | Body: `{}` empties the caller's trash; admins may pass `{"userID": N}` or `{"all": true}`. |

### Restore behavior

- The original parent directories are recreated when missing.
- Name conflicts default to `name(1).ext`. `overwrite` replaces the existing
path (requires the modify permission), `skip` leaves the item in the trash.
- Restoring requires the create permission. The target path and every path in
the restored tree are re-checked against the global and user rules.
- If the owner's scope changed after the item was deleted, the restore is
rejected with status `scopeChanged`; the item can still be purged.
- Restoring does not recreate shares that were removed when the file was deleted.

## Notes

- Deleting a user from the web interface empties that user's trash. Deleting a
user with the `filebrowser users rm` CLI command does not; an admin can still
purge the orphaned items from the Trash page with "Show all users".
- The `before_delete` / `after_delete` hooks still run around moving an item to
the trash. If a `before_delete` hook already moved the file away, the trash step
is skipped.

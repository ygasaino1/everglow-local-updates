# Online update

Server: `https://updates.everglow-wow.com` (unofficial client).

| GET | Returns |
|---|---|
| `/manifest.json` | signed release list; supports gzip and `If-None-Match` |
| `/files/<sha256>` | the blob with that hash; supports `Range` |

## Flow

1. Fetch the release list, verify its signature, cache it.
2. Scan: trust `hashes.json` where size and time still match; Repair hashes all.
3. Report files and download size. Nothing changes until the user accepts.
4. Download **everything** into `online/downloads/`, resuming partials.
5. Per file: rebuild or take the download, verify, rename, update `hashes.json`.
6. Write `installed.json`, remove `incomplete` and the downloads.

## Decisions

- **Rebuild, not in-place:** an interrupted update leaves the old file intact.
  In-place was rejected for now: losing its undo data would cost a full
  download to save about a minute.
- A power cut loses at most 8 MB of a download (`.pos` records the flushed size).
- If the server ignores `Range`, stop and ask.
- A diff that fails is listed in `bad-diffs`, so the full file is offered next.
- Deletes: only files unchanged since `hashes.json` recorded them, or matching a
  version the release lists as retired.

## Differences from the launcher

We keep no backups and no transaction journal (we refuse to run if the
launcher's exists), do not update the launcher or Shadowlands, do not stop on
unrecognized archives in `Data/`, and ignore the release's notice-cleanup fields.
The launcher rehashes patch files on each check even after our update.

## Not verified

A real `EGD1` rebuild of a server file has not been confirmed by the owner.

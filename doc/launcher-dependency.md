# What depends on the launcher

The online updater reimplements parts of `Everglow Launcher.exe`. None of it is
a published interface, so a new launcher may change it without notice.

**Basis:** launcher with file version 5.78 (product 2.5), SHA-256
`6582bef5d4ed7758e5ada28d8960f45b71225eb20aa152b90f97eb0da9a7091a`, read as IL in
December 2026. The release list of 2026-12-24 advertised launcher 5.85, which
has **not** been analyzed.

## Assumptions and where they live

| Assumption | File |
|---|---|
| Server URL, `/manifest.json` | `internal/online/manifest.go` |
| `/files/<sha256>` and `Range` | `internal/online/download.go` |
| Envelope `{payload, signature}`, both base64 | `internal/online/manifest.go` (`parse`) |
| RSA-3072, PKCS#1 v1.5, SHA-256 over the decoded payload, e=65537 | `internal/online/manifest.go` (`keyModulus`) |
| `schema` 1, `clientBuild` 12340, `realm` `Everglow` | `internal/online/manifest.go` (`parse`) |
| `files[]`: `path`, `size`, `sha256`, `kind`, `deltas[]` (`fromSha256`, `fromSize`, `sha256`, `size`) | `internal/online/manifest.go` |
| `retiredArchives[]`, `retiredDocumentation[]`: `path`, `versions[]` | `internal/online/update.go` |
| Diff format `EGD1` | `internal/online/egd.go` |
| `hashes.json`: `{path: {size, ticks, sha256}}`, ticks = .NET UTC ticks of the modification time | `internal/core/manifest.go` |
| `installed.json`: `{version, completedAt}` | `internal/online/update.go`, checked in `internal/core/manifest.go` |
| `transaction.json` exists while a launcher update is unfinished | `internal/online/update.go`, `internal/core/manifest.go` |

**EGD1:** `"EGD1"`, int64 new size, then spans until that size is reached: one
operation byte, int64 length, then int64 offset into the old file (0 = copy) or
the literal bytes (1). Little-endian. No trailing data.

## When something breaks

Start from the owner's `everglow-sync.log` (beside the `.exe`).

| Message contains | Likely cause | File to edit | What to do |
|---|---|---|---|
| "signature is invalid" | key rotated, or tampering | `internal/online/manifest.go` | Never bypass. Compare with a new launcher (below) |
| "unsupported release format" | the named field changed | `internal/online/manifest.go` | Read the new payload before widening the check |
| "cannot read the release list" | envelope or JSON types changed | `internal/online/manifest.go` | Inspect the raw response |
| "rebuilding failed" | new diff format, or changed local file | `internal/online/egd.go` | The message gives the reason |
| "is not in the expected format" | `hashes.json` or `installed.json` changed | `internal/core/manifest.go` | Compare with files a new launcher writes, then update reading and writing together |
| "GET %s: %s" (shown with the URL and status) | paths or host moved | `internal/online/download.go` | Check the strings in a new launcher |

Without any message: if the launcher redownloads our update, compare the state
files; if the game misbehaves, compare the launcher's `InstallRelease` and `Check`.

Extra JSON fields are ignored, so additions do not fail loudly. Check for new
ones when behavior differs.

## Checking a new launcher

Get the `.exe` from the owner's installation or official channel. Do not run
downloaded binaries to inspect them.

    python3 tools/check_launcher.py "Everglow Launcher.exe"

It reports whether the signing key and the expected strings are still present.
It cannot detect changed behavior. For that, read the IL (`pip install dnfile
dncil`), mainly `Everglow.UpdateEngine`: `VerifyEnvelope`, `Check`,
`DownloadGameFile`, `InstallRelease`, `Remember`.

A new key is trusted only if it comes from a launcher obtained from the official
source, never from the release list itself. Tell the owner before changing it.
Then update `keyModulus`, this document's basis and the tests.

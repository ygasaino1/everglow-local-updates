# AGENTS.md

Guide for coding agents. User-facing behavior is described in `README.md`.

## What this is

`everglow-sync`: a Windows terminal app (Go, standard library only) that updates
PC2's World of Warcraft "Everglow" folder from PC1 over the LAN, so that only
PC1 downloads updates from the internet. PC1 runs `serve`; PC2 pulls.

Assumed environment: PC2 has a slow hard disk and is on Wi-Fi. Favor sequential
I/O, resumable transfers and as little rehashing as possible.

## Layout

| Path | Contents |
|---|---|
| `internal/core/manifest.go` | Manifest parsing, path safety, source validation |
| `internal/core/plan.go` | `Scan`: compares target with source, produces the plan |
| `internal/core/apply.go` | `Apply`: resumable download, verify, swap, commit |
| `internal/core/chunk.go` | Content-defined chunking and the chunk list cache |
| `internal/core/delta.go` | Rebuilds a file from old chunks and fetched ranges |
| `internal/core/remote.go` | `Remote`: what the engine needs from a source |
| `internal/online/` | Official server: signed manifest, resumable downloads, `EGD1` |
| `menu.go` | First screen |
| `online.go` | Screens for the online update |
| `internal/lan/` | HTTP server and client, indexing status, pairing code, UDP discovery |
| `main.go` | TUI flow for both serve and update |
| `config.go` | `everglow-sync.config`; chunk sizes are deliberately not in it |
| `ui.go` | Key reading, drawing, list widget, text input |
| `fuzzy.go` | `/` filter |
| `console_windows.go` | Console modes, disk space, process check |
| `console_other.go` | Stubs so the app builds and runs on Linux for testing |
| `assets/` | Icon and version resource sources |

## Data format

PC1's `.everglow-updates/hashes.json` is HEAD. It maps a `/`-separated relative
path to `{size, ticks, sha256}`. `ticks` are .NET UTC DateTime ticks, used as the
file's modification time. `installed.json` holds the installed version.

The launcher that writes these files is third-party. How it treats a synced
folder is unverified.

## Invariants (do not break)

1. The server only reads the game files; it writes just its own
   `.everglow-sync/` (chunk cache and pairing code). It serves only manifest paths.
2. Reject manifest paths that escape the game folder or touch state folders.
3. Delete only files listed in the target's previous manifest and absent from
   HEAD. Compare paths case-insensitively.
4. A file replaces its target only after size and SHA-256 match HEAD.
5. The target's `hashes.json` is updated after each file, so it describes what
   is on disk. `installed.json`, then HEAD's `hashes.json`, are written last.
6. Cancel or kill at any point must be recoverable by running again.
7. The source must be unchanged between scan and commit.

Processing one file at a time is deliberate: it saves disk space and gives up
rollback.

Chunking parameters and the gear table define the cache and wire format. Change
them only together with the cache folder name and the API path (`/v1/`).

Discuss with the owner before changing this or any invariant.

## Online updater

Verify the manifest signature before using it. Download all
blobs before changing the game, never refetch a complete one, and ask before
restarting a partial download. The protocol and `EGD1` were read from Everglow
Launcher 2.11 and may change with a new launcher.

## Build and test

    gofmt -l .
    go vet ./...
    GOOS=windows go vet ./...
    go test ./...
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o everglow-sync.exe .

- Add no dependencies without agreement.
- Cover changes to `internal/core` with tests.
- To exercise the TUI on Linux, drive the binary through a pseudo-terminal
  against temporary folders. This does not replace a test on Windows.

## Resources

`rsrc_windows_amd64.syso` is generated and committed. Do not edit it. After
changing `assets/app.rc.in` or the icon (`assets/make_icon.py`, main color
`#d97352`, white "EG"), run `assets/build_resource.sh` (needs MinGW `windres`).

## Release

`.github/workflows/release.yml` tests and builds on Windows. Pushing a `v*` tag
publishes a release; `v0.x` and suffixed tags are pre-releases. The tag sets the
app version and file properties. Tag only when the owner wants a release.

## Known gaps

- Traffic is unencrypted HTTP; the pairing code is sent in clear text.
- Discovery uses UDP broadcast, which some networks block.
- Little automated coverage of the TUI, none of the Windows-specific code.

## Working with the owner

Propose the design before large changes, state tradeoffs plainly and say what
was not tested. Never commit tokens or other secrets.

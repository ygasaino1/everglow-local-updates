# AGENTS.md

Guide for coding agents. User-facing behavior is described in `README.md`.

## What this is

`everglow-sync`: a Windows terminal app (Go, standard library only) that updates
PC2's World of Warcraft "Everglow" folder from PC1 over an SMB share, so that
only PC1 downloads updates from the internet.

Assumed environment: PC2 has a slow hard disk and is on Wi-Fi. Favor sequential
I/O, resumable transfers and as little rehashing as possible.

## Layout

| Path | Contents |
|---|---|
| `internal/core/manifest.go` | Manifest parsing, path safety, source validation |
| `internal/core/plan.go` | `Scan`: compares target with source, produces the plan |
| `internal/core/apply.go` | `Apply`: resumable download, verify, swap, commit |
| `main.go` | TUI flow: source, target, mode, scan, report, transfer, summary |
| `ui.go` | Key reading, drawing, list widget, text input |
| `fuzzy.go` | `/` filter |
| `console_windows.go` | Console modes, shares, disk space, process check |
| `console_other.go` | Stubs so the app builds and runs on Linux for testing |
| `assets/` | Icon and version resource sources |

## Data format

PC1's `.everglow-updates/hashes.json` is HEAD. It maps a `/`-separated relative
path to `{size, ticks, sha256}`. `ticks` are .NET UTC DateTime ticks, used as the
file's modification time. `installed.json` holds the installed version.

The launcher that writes these files is third-party. How it treats a synced
folder is unverified.

## Invariants (do not break)

1. Never write to the source.
2. Reject manifest paths that escape the game folder or touch state folders.
3. Delete only files listed in the target's previous manifest and absent from
   HEAD. Compare paths case-insensitively.
4. A file replaces its target only after size and SHA-256 match HEAD.
5. The target's `hashes.json` is updated after each file, so it describes what
   is on disk. `installed.json`, then HEAD's `hashes.json`, are written last.
6. Cancel or kill at any point must be recoverable by running again.
7. The source must be unchanged between scan and commit.

Processing one file at a time is deliberate: it saves disk space and gives up
rollback. Discuss with the owner before changing this or any invariant.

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

- LAN discovery scans only the local /24.
- Share listing parses `net view` output and assumes English Windows.
- Little automated coverage of the TUI, none of the Windows-specific code.

## Working with the owner

Propose the design before large changes, state tradeoffs plainly and say what
was not tested. Never commit tokens or other secrets.

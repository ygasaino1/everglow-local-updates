# Architecture

| Path | Contents |
|---|---|
| `main.go` | Startup, LAN update and serve screens, folder browser |
| `online.go` | Online update screens |
| `menu.go` | First screen |
| `appupdate.go`, `internal/selfupdate/` | The app updating itself from GitHub releases |
| `ui.go`, `fuzzy.go` | Shared screen layout, keys, list widget, `/` filter |
| `errorlog.go` | `everglow-sync.log` |
| `config.go` | `everglow-sync.config` |
| `console_windows.go` | Console modes, disk space, sleep, process check |
| `console_other.go` | Stubs for building and testing on Linux |
| `internal/core/` | Manifest, scan and apply for LAN sync; chunking; path safety |
| `internal/lan/` | HTTP server and client, pairing code, discovery, status |
| `internal/online/` | Official server: signed release list, downloads, `EGD1` |
| `assets/`, `rsrc_windows_amd64.syso` | Icon and file properties |
| `tools/check_launcher.py` | Checks a new launcher against our assumptions |

## Folders inside the game

| Path | Owner | Contents |
|---|---|---|
| `.everglow-updates/` | the launcher's format | `hashes.json`, `installed.json` |
| `.everglow-sync/chunks/` | us | chunk lists, named by file SHA-256 |
| `.everglow-sync/staging/` | us | LAN partial downloads |
| `.everglow-sync/code` | us | serve pairing code |
| `.everglow-sync/online/` | us | cached release list, downloads, rebuilds, `bad-diffs`, `incomplete` |

`hashes.json` is the link between the two update paths: an online update writes
it, and serve reads it as the source of truth. `online/incomplete` marks a half
updated folder, which serve refuses to share.

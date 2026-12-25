# everpatch

`everpatch` is the project; the app it builds is `everglow-sync.exe`.

Keeps a World of Warcraft "Everglow" folder up to date while spending as little
internet data as possible. Download `everglow-sync.exe` from **Releases**.

| Key | Action |
|---|---|
| `O` | **Online update:** from the official server, showing the download size first |
| `L` | **LAN update:** from another PC, using no internet data |
| `S` | **Serve:** let another PC update from this one |
| `U` | **App update:** install a newer `everglow-sync`, stable ones by default |

## LAN update

1. On PC1, update the game, start the app and press `S`. Allow it through
   Windows Firewall on **private networks** only.
2. On PC2, close the game, press `L`, pick PC1 and type its pairing code.

Traffic is not encrypted; use it only on a network you trust. Changed files of
64 MB or more fetch only the parts that differ.

## Online update (experimental)

An unofficial client; check the server's rules before relying on it. Press `O`,
pick the game folder and review the report before accepting. Diffs are used when
the server offers one for your version. Downloads resume if interrupted. Start
the game with `Wow.exe`.

If an update stops partway, run it again before playing.

## Updating the app

Releases marked "pre-release" on GitHub are experimental. By default the app
only mentions them; set `update_channel = experimental` in the config to install
them. It never downgrades.

The app only checks when you press `U`, and shows the size and changes before
downloading. It verifies the file's checksum, checks that it starts, then
replaces itself. The checksum does not prove who published a release: protect
write access to the repository.

## When something fails

Errors are also written to `everglow-sync.log` beside the `.exe`. It can contain
folder paths, but no pairing code.

## Settings

`everglow-sync.config` is created beside the `.exe`: `delta_min_mb`,
`stall_timeout_s` and `port` (same on both PCs).

## Development

See `AGENTS.md` and `doc/`.

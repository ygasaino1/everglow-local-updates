# everglow-local-updates

Update a second PC's game folder over the LAN, so only one PC spends internet data.

PC1 runs the launcher and then `everglow-sync.exe` in **serve** mode. PC2 runs
the same `.exe` and pulls what differs, using PC1's
`.everglow-updates/hashes.json` as HEAD. No Windows file sharing is needed.

The first screen shows the game folder, installed release and last LAN PC.
Press `O` for an online update, `L` for a LAN update or `S` to serve.

## Setup

1. On PC1, let the launcher finish, then start `everglow-sync.exe`, choose
   **Serve** (`S`) (or run `everglow-sync.exe serve "C:\path"`).
2. Allow it through Windows Firewall on **private networks** only.
3. On PC2, close the game, run `everglow-sync.exe`, choose **LAN update** (`L`),
   pick PC1 and type the 6-digit pairing code it shows.

## Large files

Changed files of 64 MB or more (configurable) are split into content-defined chunks (about
256 KB). PC2 fetches only chunks its old copy lacks, rebuilds the file and
checks its SHA-256, falling back to a full download if that fails. Chunk lists
are cached in `.everglow-sync/chunks/`, named after each file's hash. PC1
indexes large files in the background when serving starts, so the first run
reads most of the game data once.

## Online update (experimental)

Updates a game folder from the official server without the launcher. It is an
unofficial client; check the server's rules before relying on it.

- The release list is signature-checked with the launcher's public key.
- The report shows files and download size before anything is fetched. Diffs
  (`EGD1`) are used when your copy is a version the server offers one for.
- Everything is downloaded before the game is changed. Downloads resume; a
  finished one is never fetched again.
- Each file is rebuilt beside the old one, verified, then swapped in.
- `.everglow-updates/hashes.json` and `installed.json` are updated, so LAN
  sync keeps working. Start the game with `Wow.exe`.

Downloads live in `.everglow-sync/online/`. While `incomplete` exists there, the
folder is half updated: run the update again before playing.

## Settings

On first run the app writes `everglow-sync.config` beside the `.exe`:
`delta_min_mb`, `stall_timeout_s` and `port`. Restart after editing it. The port
must match on both PCs. Each PC uses its own `delta_min_mb`: PC1's decides what
is indexed in advance, PC2's what is fetched as a delta. PC2 warns when they differ.
Both screens show indexing progress; cached lists are served immediately.

## Security

PC1 serves only files listed in its manifest, read-only, to clients that have
the pairing code (stored in `.everglow-sync/code`; delete it to get a new one).
Traffic is **not encrypted**. Use it only on a network you trust, and do not
forward the port (default 47800; TCP, and UDP for discovery) to the internet.

## Choosing folders

The target defaults to the folder `everglow-sync.exe` is in. A folder that is
neither empty nor a game folder can still be chosen with `c`; check the report
before accepting. Press `/` in any list to fuzzy-filter it.

## Modes

- **Sync** trusts PC2's manifest. A file is hashed only when size, time or the
  manifest entry makes it doubtful.
- **Repair** hashes every PC2 file listed in PC1's manifest.

## Safety

- Files are processed one at a time into `.everglow-sync/staging/`, verified by
  SHA-256, then renamed into place.
- Lost connections are retried; partial downloads resume on the next run.
- An interrupted run leaves a mix of old and new files. **Run it again before
  playing.** `installed.json` is only updated once everything has finished.
- Only files listed in PC2's previous manifest are ever deleted.
- Do not run the launcher on PC1 while PC2 is updating.

## Build

    go test ./...
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o everglow-sync.exe .

## Not yet tested

Serve mode, LAN discovery and the firewall prompt on real Windows machines, and
launcher behavior on PC2.

## Download and release

Get `everglow-sync.exe` from the repository's **Releases** page. To publish a new one:

    git tag v0.2.0
    git push origin v0.2.0

## Icon and file properties

`assets/make_icon.py` draws `assets/everglow.ico`; `assets/app.rc.in` holds the
text shown under Properties > Details. After changing either, run
`assets/build_resource.sh`. The release build runs it with the tag's version.

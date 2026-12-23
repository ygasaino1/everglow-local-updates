# everglow-local-updates

Update a second PC's game folder over the LAN, so only one PC spends internet data.

PC1 runs the launcher. PC2 runs `everglow-sync.exe`, which copies what differs,
using PC1's `.everglow-updates/hashes.json` as HEAD. PC1 is only ever read.

## Setup

1. On PC1, share the game folder **read-only** (a dedicated local account is best).
2. On PC2, open `\\PC1\<share>` in Explorer once to sign in.
3. Close the game and launcher, then run `everglow-sync.exe` on PC2.

## Choosing folders

The target defaults to the folder `everglow-sync.exe` is in. A folder that is
neither empty nor a game folder can still be chosen with `c`; check the report
before accepting. Press `/` in any list to fuzzy-filter it.

## Modes

- **Sync** trusts PC2's manifest. A file is hashed only when size, time or the
  manifest entry makes it doubtful.
- **Repair** hashes every PC2 file listed in PC1's manifest.

## Safety

- Files are processed one at a time into `.everglow-sync/`, verified by SHA-256,
  then renamed into place. Extra space needed is about the largest changed file.
- Lost connections are retried; partial downloads resume on the next run.
- An interrupted run leaves a mix of old and new files. **Run it again before
  playing.** `installed.json` is only updated once everything has finished.
- Only files listed in PC2's previous manifest are ever deleted.

## Build

    go test ./...
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o everglow-sync.exe .

## Not yet tested

The TUI, share discovery (`net view`, English Windows) and launcher behavior on
PC2 need testing on real Windows machines.

## Download and release

Get `everglow-sync.exe` from the repository's **Releases** page. To publish a new one:

    git tag v0.2.0
    git push origin v0.2.0

## Icon and file properties

`assets/make_icon.py` draws `assets/everglow.ico`; `assets/app.rc.in` holds the
text shown under Properties > Details. After changing either, run
`assets/build_resource.sh`. The release build runs it with the tag's version.

# Development

## Build and test

    gofmt -l .
    go vet ./...
    GOOS=windows go vet ./...
    go test ./...
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o everglow-sync.exe .

Cover changes to `internal/` with tests. Exercise screens on Linux by driving
the binary through a pseudo-terminal against temporary folders. This does not
replace a test on Windows.

## Screens

Every screen goes through `show` or `choose` in `ui.go`: title bar with the
`section` name and version, status lines made with `field`, a rule, content and
key hints. Menu choices are made with `item` and have a letter shortcut. Color
is for state: green add or ready, yellow replace or caution, red delete or error.

## Resources

After changing `assets/app.rc.in` or `assets/make_icon.py`, run
`assets/build_resource.sh` (needs MinGW `windres`). Do not edit the `.syso`.

## Release

The workflow tests and builds on Windows. Pushing a `v*` tag publishes a release
as a pre-release, which the app treats as experimental. The owner makes it
stable by unticking "pre-release" on GitHub. Tag only when the owner wants one.

Installed apps update themselves from these releases, so keep the asset names
`everglow-sync.exe` and `SHA256SUMS.txt` and the `--version` output (the tag).
Commit subjects become the release notes users read.

## Known gaps

- Little automated coverage of screens, none of the Windows-specific code.
- LAN traffic is unencrypted. Discovery broadcasts can be blocked by networks.

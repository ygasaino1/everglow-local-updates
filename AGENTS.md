# AGENTS.md

Entry point for coding agents. Read this, then only the documents your task needs.

`everglow-sync` is a Windows terminal app (Go, standard library only) that keeps
a World of Warcraft "Everglow" (3.3.5a private server) folder up to date:

- **LAN update:** PC2 pulls from PC1 (`serve` mode), using no internet data.
- **Online update:** pulls from the official server without the launcher.

The owner's PC2 has a slow hard disk and Wi-Fi, and the internet plan is
metered. **Never spend data or disk time without a reason.** The game is started
with `Wow.exe`, not the launcher.

## Documents

| Read | When |
|---|---|
| `doc/architecture.md` | finding your way around the code |
| `doc/lan-sync.md` | changing serve mode, chunking or delta transfer |
| `doc/online-update.md` | changing the online updater |
| `doc/launcher-dependency.md` | **a new launcher or release misbehaves**, or you touch signatures, schemas or `.everglow-updates/` |
| `doc/development.md` | building, testing, UI conventions, releasing |

`README.md` is for users. Keep these documents true when behavior changes.

## Rules

1. Game files are deleted only when provably ours to delete (see the two
   update documents).
2. A file replaces another only after its SHA-256 is verified.
3. Never skip or weaken the manifest signature check.
4. A finished download is never fetched again. Ask before restarting a partial one.
5. Add no dependencies without agreement.
6. Never commit tokens or other secrets.

## Working with the owner

Propose the design before large changes (options for visual changes), state
tradeoffs plainly and say what was not tested.

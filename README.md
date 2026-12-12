# macsweep

**Find out what is filling your Mac's disk, and clean only what is safe to clean.**

[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS-lightgrey?logo=apple)](#requirements)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

[Leia em português](README.pt-BR.md)

macOS lumps dozens of gigabytes into an opaque "System Data" bar. For developers, most
of it is regenerable junk: Docker's virtual disk, package-manager stores, `.next`
builds, old Playwright browsers, Electron caches. Paid cleaners will remove it, but
they are closed boxes, and when your machine holds client `.env` files and SSH keys,
"trust us" is not good enough.

macsweep is a small, auditable, single-binary alternative. It measures every known
hiding spot, explains each one in plain language, and removes things only through a
safety guard that refuses anything that looks like a secret or source code.

> On the author's machine the first run took the disk from **2.4 GB free (99% full) to
> 28.9 GB free** in one pass, without touching a single project file.

| Review before deleting | Every cleanup is confirmed |
|---|---|
| ![Rule detail with per-item sizes](docs/rule-detail.png) | ![Confirmation dialog for the safe cleanup](docs/confirm-dialog.png) |

> The interface and CLI messages are currently in **Brazilian Portuguese**.

## Features

- **28 rules** covering Docker (including unused volumes, one by one), pnpm, npm, Homebrew, Go, nvm, Playwright, Xcode and
  simulators, app and Electron caches, stale `node_modules`, build folders, old
  downloads, huge files, retired AI-tool folders, the Trash and APFS snapshots.
- **Real sizes.** It counts allocated blocks, not apparent size, so sparse files like
  `Docker.raw` report what they actually use. Hard links are counted once, and it
  reports what is *reclaimable*, not just what is *there*.
- **Three risk levels.** `safe` regenerates on its own, `review` is probably unused but
  needs a look, and `info` only explains the space and is never cleaned.
- **Uses each tool's own cleanup command.** `docker builder prune`, `pnpm store prune`,
  `brew cleanup`, `go clean`, `xcrun simctl delete unavailable`. It never rummages inside
  a tool's internal files. Docker volumes are never removed.
- **Local web UI** with per-item selection and confirmation dialogs.
- **Disk explorer** that drills into any folder, fills in sizes as they are measured,
  explains what well-known folders are, and offers *Reveal in Finder* and *Move to Trash*
  on every item the safety guard allows.
- **Scheduled cleanup** through a launchd agent that runs only `safe` rules weekly and
  posts a macOS notification with the result.
- **Audit log** of every action in `~/Library/Logs/macsweep/actions.jsonl`.
- No dependencies, no telemetry, no network access beyond the commands it runs.

## Safety model

Every deletion, whichever rule requested it, goes through
[`internal/safety`](internal/safety/safety.go), which is covered by tests:

- **Home only.** Nothing outside your home folder. Never the home folder itself, nor
  container folders such as `Documents`, `Library` or `Library/Caches`.
- **Untouchable paths.** `~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.config`, `~/.kube`,
  `~/.docker`, `~/.npmrc`, `~/.claude`, `~/.local`, Keychains, Preferences, iCloud Drive, Mail, Messages. Also any folder that *contains*
  one of them. Add your own with `extraProtected`.
- **Projects are read-only** except for `node_modules` and build output (`.next`,
  `.turbo`, `.svelte-kit`, `.nuxt`, `.angular`, `.parcel-cache`, Rust `target` next to a
  `Cargo.toml`).
- **Secret scan.** Before a permanent delete, the folder is walked. If it holds `.env*`,
  `*.pem`, `*.key`, `*.p12`, `id_rsa*`, `credentials*`, `npmrc`, a `.git` repository and
  `auth.json` and similar, the deletion is **refused**. Moving such a folder to the Trash
  from the explorer shows a warning first.
- **Tool folders go to the Trash only.** `~/.codex`, `~/.cursor`, `~/.jcode` and similar can
  hold login tokens, so they are never deleted in one step.
- **Docker volumes** are removed only one by one, from an explicit selection, and only
  when no container uses them.
- **No symlinks** are followed or deleted.
- **Your files go to the Trash.** Downloads, large files and iOS backups are moved to the
  Trash, never deleted outright.
- **Locked-down UI.** The server binds to `127.0.0.1` only, checks the `Host` header
  (against DNS rebinding), requires a per-launch token for any cleanup, and only accepts
  paths that came from its own last scan. A strict CSP is applied.

The guard errs on the side of refusing. A false refusal costs you one manual delete; a
false approval could cost you a client's credentials.

## Requirements

- macOS. Developed and tested on macOS 26 (Apple silicon). Intel builds are provided.
- Optional: the tools you want cleaned (Docker Desktop, pnpm, Homebrew, Go, Xcode).
  Missing tools are reported as unavailable.
- Recommended: **Full Disk Access** for the terminal app you run macsweep from. macOS
  does not let any app grant this to itself; the UI shows a banner with an *Open Settings*
  button that jumps straight to the right list. Without it, macsweep still works, but some
  folders show partial sizes and the Trash rule only sees items macsweep put there.

## Install

**With Go:**

```sh
go install github.com/BenitoPedro13/macsweep/cmd/macsweep@latest
```

Make sure `$(go env GOPATH)/bin` is on your `PATH`.

**Prebuilt binary** (from [Releases](https://github.com/BenitoPedro13/macsweep/releases)):

```sh
# Apple silicon; use darwin_amd64 for Intel Macs
curl -L https://github.com/BenitoPedro13/macsweep/releases/latest/download/macsweep_darwin_arm64.tar.gz | tar xz
sudo mv macsweep /usr/local/bin/
```

The binaries are not notarized. If you download through a browser, clear the
quarantine flag with `xattr -d com.apple.quarantine /usr/local/bin/macsweep`.

**From source:**

```sh
git clone https://github.com/BenitoPedro13/macsweep.git
cd macsweep && go install ./cmd/macsweep
```

## Usage

```sh
macsweep                  # disk summary
macsweep serve            # open the UI at http://127.0.0.1:7777
macsweep scan             # measure every rule in the terminal
macsweep clean npm-cache pnpm-cache        # dry run: shows the plan, deletes nothing
macsweep clean npm-cache pnpm-cache --yes  # actually clean
macsweep tree ~/Library   # size of each item in a folder
macsweep rules            # list rules, their risk and whether they run automatically
macsweep version
```

`scan` and `clean` accept `--json` for scripting.

### Scheduled cleanup

```sh
macsweep schedule install --weekday 0 --hour 11   # every Sunday at 11:00
macsweep schedule status
macsweep schedule uninstall
```

The agent runs `macsweep auto`. It cleans only rules that are both `safe` and listed in
`autoRules`, writes to `~/Library/Logs/macsweep/auto.log`, and notifies you, with a
warning if free space is still below `lowDiskGB`.

## Rules

| ID | Risk | Action |
|---|---|---|
| `docker-build-cache` | safe | `docker builder prune -af` |
| `docker-containers` | review | `docker container prune -f` (named volumes untouched) |
| `docker-volumes` | review | `docker volume rm`, one selected volume at a time, never all at once |
| `docker-images` | review | `docker image prune -af` (containers and volumes untouched) |
| `docker-disk` | info | size of `Docker.raw`; it only shrinks while Docker Desktop runs |
| `pnpm-store` | safe | `pnpm store prune` |
| `pnpm-cache` | safe | delete pnpm metadata cache |
| `npm-cache` | safe | delete `~/.npm/_cacache`, `_npx`, `_logs` |
| `homebrew` | safe | `brew cleanup --prune=all -s` |
| `go-build-cache` | safe | `go clean -cache` |
| `go-mod-cache` | review | `go clean -modcache` |
| `nvm-old` | review | delete Node versions other than nvm's default and the active one |
| `dot-cache` | review | items in `~/.cache` |
| `user-caches` | safe | items in `~/Library/Caches` |
| `playwright-old` | safe | every Playwright browser except the newest of each kind |
| `electron-caches` | safe | `Cache`, `Code Cache`, `GPUCache`… inside Application Support |
| `user-logs` | safe | `~/Library/Logs` |
| `node-modules-stale` | review | `node_modules` of projects untouched for `staleDays` |
| `build-artifacts` | review | `.next`, `.turbo`, `target`… in your project folders |
| `xcode-derived-data` | safe | Xcode DerivedData |
| `simulators-unavailable` | safe | `xcrun simctl delete unavailable` |
| `ios-device-support` | review | iOS, watchOS and tvOS DeviceSupport symbols |
| `ios-backups` | review | iPhone/iPad backups → Trash |
| `downloads-old` | review | old, large items in Downloads → Trash |
| `large-files` | review | files above `largeFileMB` → Trash |
| `trash` | review | empty the Trash (without Full Disk Access: only items macsweep moved there) |
| `snapshots` | info | local APFS snapshots |
| `dev-tool-dirs` | review | AI-tool and toolchain folders (`.jcode`, `.codex`, `.cursor`, `.rustup`…) → Trash, with install status |

## Configuration

`macsweep config` creates `~/.config/macsweep/config.json` with the defaults:

```json
{
  "projectRoots": ["Documents", "Desktop", "Developer", "code", "projects", "dev", "src"],
  "staleDays": 30,
  "downloadsDays": 90,
  "downloadsMinMB": 50,
  "largeFileMB": 1024,
  "autoRules": ["pnpm-store", "pnpm-cache", "npm-cache", "homebrew", "go-build-cache",
                "playwright-old", "xcode-derived-data", "simulators-unavailable",
                "docker-build-cache", "user-logs"],
  "lowDiskGB": 15,
  "extraProtected": [],
  "port": 7777
}
```

Relative paths are resolved against your home folder.

## What "System Data" actually is

Most of it is what macsweep lists: Docker's virtual disk, caches under `~/Library`,
package-manager stores and **local APFS snapshots**. Snapshots named
`com.apple.os.update-…` belong to macOS updates and go away once the update completes
(a restart helps). macOS does not expose their size, so the gap between "used" and what
any tool can measure usually lives there.

## Known limitations

- **APFS clones.** On macOS, pnpm installs packages as copy-on-write clones that share
  blocks with its store. Sizes of `node_modules` and the store overlap, and how much
  `pnpm store prune` frees is only known after it runs (shown as `?`).
- `Docker.raw` only returns free space to macOS while Docker Desktop is running (just
  opening it often shrinks the file a lot). Docker rules need Docker Desktop running; the
  UI has an *Open Docker Desktop* button.
- macOS-only by design.

## Development

```sh
go test ./...
go run ./cmd/macsweep serve
```

```
cmd/macsweep        CLI entry point
internal/fsize      disk usage: allocated blocks, hard links counted once
internal/rules      where to look and how to clean each thing
internal/safety     the guard: what must never be deleted
internal/clean      runs an action and writes the audit log
internal/trash      moves to the Trash and remembers what it moved
internal/schedule   launchd agent
internal/web        local server and UI (vanilla HTML/CSS/JS embedded in the binary)
```

To add a rule, append it to `rules.All` in
[`internal/rules/rules.go`](internal/rules/rules.go). Give it a risk, an action and a
`find` function. Deletions automatically go through the safety guard.

## License

[MIT](LICENSE)

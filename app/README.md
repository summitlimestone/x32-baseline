# Baseline Manager

A desktop app for the sound booth that looks after `scenes/BASELINE.scn` and
the channel presets in `presets/`, so nobody has to touch git directly.

## What it does

- **Unsaved changes**: shows what's different from the last backup in mixer
  terms, grouped by strip with the scribble-strip name and color:
  *"Ch 3 Keys: Fader −8.7 dB → −5.2 dB (▲ +3.5 dB)"*,
  *"→ Bus 9–10 (LS Vox) level"*, *"DCA groups: Band, KEYS → Band"*.
  EQ changes include a before/after curve, preamp gain shows on the channel it
  feeds (following the input routing), and linked stereo pairs are shown once.
- **Save backup**: one button. Pick your name (remembered on this computer),
  optionally say what you changed, and it is committed with a date/time
  stamp and pushed to `main` on GitHub. The commit is made with the shared
  account's email, but the **author name** is the person who saved it and a
  `Saved-by:` line is added, so history shows who did what.
- **History & rollback**: every backup with who/when/what. Click the
  channel tags (coloured like their scribble strips, sorted into Inputs,
  Buses, DCAs, Presets… tabs) and setting tags (grouped as Processing, Mix
  and Setup) at the top to show only the backups that changed them, e.g.
  *Ch 3 Keys* + *EQ*. Each tag shows how many backups match. A backup's
  details have the same tags, counting its changed settings, to narrow
  what's shown of that one backup.
  "Roll back to this…" puts the old files back as *unsaved changes* so you
  can check them and save a new backup. Nothing in the history is ever lost.
- **USB stick**: bring in a `.scn` / `.chn` saved on the console, or copy the
  baseline and presets onto a stick to load on the console.
- **Console (beta)**: read the baseline or a channel preset straight from the
  X32, or send it, over OSC (UDP 10023). **Not yet tested on a real
  console.** It is tested against a simulated X32 that follows the published
  protocol. Try it on a console that isn't in use before relying on it.

## Building

Needs Go 1.26+ (it downloads itself if your Go is 1.21+), and on Linux
`libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config gcc`.

```sh
make linux     # this machine           -> build/bin/baseline-manager
make debian    # for the Debian booth PC, built in a Debian 12 container
               # (podman or docker)     -> build/bin/baseline-manager-debian
make windows   # cross-compiled .exe    -> build/bin/baseline-manager.exe
make test
```

With [Nix](https://nixos.org) (flakes enabled) nothing else is needed. From
anywhere in this repo:

```sh
nix run            # build and start the app
nix profile add    # install it, with an app menu entry
nix develop        # shell with Go, GTK and WebKit for the make commands above
```

The package is in `packaging/package.nix`. After changing `go.mod`, update its
`vendorHash`. `nix flake update` moves to newer Go, GTK and WebKit versions.

macOS builds need to be done on a Mac (`go build -tags desktop,production`).

## Installing on the workstation

1. Clone this repo on the workstation and make sure `git push` works from
   the shared account (credential helper or SSH key). The app uses the
   system `git`, so whatever works in a terminal works in the app. It
   never asks for a password.
2. Copy the built binary into `app/build/bin/` (or build there), then run
   `app/packaging/install.sh`. It installs to `~/.local/bin` and adds
   **Baseline Manager** to the app menu, pointed at this repo.

The Debian runtime needs `libgtk-3-0` and `libwebkit2gtk-4.1-0`
(`sudo apt install libwebkit2gtk-4.1-0`).

Settings (repo folder, console IP, list of names) are stored in
`~/.config/baseline-manager/settings.json`.

## How backups map to git

| In the app                 | In git                                                     |
|----------------------------|------------------------------------------------------------|
| Unsaved changes            | working tree changes under `scenes/BASELINE.scn`, `presets/` |
| Save backup                | `git add` + `git commit --author "Name <shared email>"` + `git push origin main` |
| Backup not uploaded yet    | local commit not on `origin/main` (push failed, e.g. offline) |
| Get newer backups          | `git pull --rebase` (only when there are no unsaved changes) |
| Roll back                  | `git restore --source=<backup>` of the files, then review and save |
| Undo changes               | `git restore` from the last commit                         |

Only the baseline scene and presets are ever staged or committed; other files
in the repo are left alone. If an upload hits a conflict (someone changed the
same settings from another computer), the backup is kept locally and the app
asks for help instead of guessing.

## Code layout

- `internal/x32`: parses scene/preset text and describes differences.
- `internal/repo`: the git operations, limited to the baseline and presets.
- `internal/console`: X32 OSC client (`/node` to read, `/` to write text lines).
- `app.go`, `console_app.go`: methods the UI calls.
- `frontend/dist`: the UI (plain HTML/CSS/JS, no build step).

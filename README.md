# DevLinger

**What's still running?**

You close the editor and the Vite server keeps its port. The Compose stack
keeps its database, and the Supabase containers keep their memory. DevLinger
sits in the Linux tray, lists what is still running by project, and stops it
from the menu. When an editor closes a project and leaves services behind,
DevLinger tells you.

```text
shop :5173, :5432     ▸    Stop all (2)
api :8000             ▸    ──────────────────────────
Other listeners (1)   ▸    Stop Vite :5173
──────────────────         Stop Docker Compose (1) :5432
Stop everything       ▸    ──────────────────────────
                           Open localhost:5173
```

## Install

On Debian or Ubuntu (amd64), install from the signed APT repository:

```sh
curl -fsSL https://andre-lmarinho.github.io/dev.linger/install.sh | bash
```

The script adds the repository, installs the package, and starts DevLinger if
you are in a desktop session and it is not already running. It is built from
[`scripts/install.sh.in`](scripts/install.sh.in) and
[`metadata.sh`](metadata.sh), so you can read it first.

Update with `sudo apt update && sudo apt upgrade`, then restart the app. Remove
it with `sudo apt remove devlinger`. The repository stays until you delete
`/etc/apt/sources.list.d/devlinger.list` and `/usr/share/keyrings/devlinger.gpg`.
If you installed the `v0.1.0` DEB, run the install command once to move to the
repository.

For other distributions, the
[latest release](https://github.com/andre-lmarinho/dev.linger/releases/latest)
has a DEB, an RPM, an AppImage, and `SHA256SUMS`. Remove the RPM with
`sudo rpm -e devlinger`. The AUR package is not published yet; Arch users can
run `scripts/build-aur.sh VERSION` with a released version, then `makepkg` in
`dist/aur`.

To build from source you need Go 1.27.3 or later:

```sh
go build -o devlinger . && ./devlinger
```

DevLinger needs a session D-Bus and a tray that provides a
StatusNotifierWatcher. On GNOME that usually means the AppIndicator extension.
Docker is optional.

## The menu

Each project gets a submenu named after the directory its servers and Compose
containers run in. It lists a stop action for each service with its ports, and
an Open action for each development server. Projects with more than one service
also get Stop all. When more than one project is running, Stop everything asks
for one more click.

Listeners DevLinger does not recognize go under Other listeners, by process
name. You can stop them one at a time, and bulk stops never include them.

The menu refreshes every 10 seconds and each time you open it. If a stop fails,
a desktop notification says why.

## When you close your editor

If an editor closes a project whose services keep running, DevLinger shows a
notification that lists them, with a button that stops exactly those. Dismiss
it to keep them running.

A project counts as open while an editor process runs in its directory or in a
directory that contains it. DevLinger recognizes VS Code, VSCodium, Cursor,
Windsurf, Zed, Neovim, Vim, Helix, Emacs, and Sublime Text, but not JetBrains
IDEs. VS Code and its forks count only while an extension runs a language
server for the project, which most do once you open a source file. A project
gets no notification unless DevLinger has seen it open.

## What it finds

DevLinger reads TCP listeners from `/proc` and matches them to processes owned
by your user. It names Next.js, Astro, Vite, Nuxt, Angular, NestJS, Remix,
Storybook, Expo, Python's HTTP server, Django, Flask, Uvicorn, Gunicorn, and
PHP's built-in server. [`catalog.go`](internal/monitor/catalog.go) lists the
exact entrypoints and argument order. Other processes appear by executable
name. Sockets shared by several processes, and processes DevLinger cannot read,
are left out.

Running Docker containers are grouped by Compose project. Some Compose projects
do not record their directory, such as the containers the Supabase CLI starts.
Such a project joins the directory with the same name when exactly one is in
use.

## How it stops things

Before it sends `SIGTERM`, DevLinger checks that the process ID still belongs
to the process it listed. It does not signal the process tree or escalate to
`SIGKILL`. For a Docker entry, it asks Docker to stop the container, or each
container of the Compose project, and does not force them after a timeout.

## Docker socket

DevLinger only talks to local Unix sockets. Remote hosts and Docker CLI
contexts are not supported. If `DOCKER_HOST` is set, it must have the
`unix:///absolute/path` form. Otherwise DevLinger uses
`$XDG_RUNTIME_DIR/docker.sock` when that path is a socket, then
`/var/run/docker.sock`. If the chosen socket is inaccessible, it does not try
another.

Access to the Docker socket gives control over the Docker daemon and its
containers. Treat it as privileged.

## Autostart

The DEB, RPM, and AUR packages start DevLinger at login through
`/etc/xdg/autostart/io.github.devlinger.DevLinger.desktop`. To turn that off
for your user, copy the file to `~/.config/autostart/` and add `Hidden=true`
under `[Desktop Entry]`.

## Contributing

Tests, package layouts, benchmarks, and the release process are in
[CONTRIBUTING.md](CONTRIBUTING.md).

Licensed under the [MIT License](LICENSE).

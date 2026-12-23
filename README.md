# DevLinger

**What's still running?**

You close the editor and the Vite server keeps its port. The Compose stack
keeps its database, and the Supabase containers keep their memory. DevLinger
sits in the Linux tray, lists what is still running by project, and stops it
from the menu. When an editor closes a project and leaves services behind,
DevLinger tells you.

![VS Code closes on a project named shop. A DevLinger notification lists Vite on port 5173 and Docker Compose on port 5432 as still running. A click on Stop all (2) stops both, and the tray menu then says Nothing left running.](docs/demo.gif)

## Install

You need:

- Linux on x86_64
- a session D-Bus, which desktop sessions normally start
- a tray that provides a StatusNotifierWatcher. On GNOME that usually means
  the [AppIndicator extension](https://extensions.gnome.org/extension/615/appindicator-support/).
  Without a tray, DevLinger waits for one and shows nothing.

Docker is optional.

### Download

Get a package and `SHA256SUMS` from the
[latest release](https://github.com/andre-lmarinho/dev.linger/releases/latest),
then run the commands in the download directory.

| Format | Install or run | Remove |
| --- | --- | --- |
| DEB | `sudo apt install ./devlinger_*_amd64.deb` | `sudo apt remove devlinger` |
| RPM | `sudo dnf install ./devlinger-*.x86_64.rpm` | `sudo rpm -e devlinger` |
| AppImage | `chmod +x DevLinger-*.AppImage && ./DevLinger-*.AppImage` | Delete the file |

To check the files you downloaded:

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

The AppImage needs FUSE and `fusermount`. If it cannot mount, install your
distribution's `fuse3` package or add `--appimage-extract-and-run` to the
command.

DevLinger only signals processes your user owns. It checks that the process ID
still belongs to the process it listed before it sends `SIGTERM`, and it never
sends `SIGKILL`. For containers, it only talks to the local Docker socket.

### APT repository

On Debian or Ubuntu, the signed APT repository also gives you updates through
`apt`. Download the installer and read it, then run it:

```sh
curl -fsSLO https://andre-lmarinho.github.io/dev.linger/install.sh
less install.sh
```

```sh
bash install.sh
```

Or in one step:

```sh
curl -fsSL https://andre-lmarinho.github.io/dev.linger/install.sh | bash
```

The script adds the repository, installs the package, and starts DevLinger if
you are in a desktop session and it is not already running. It is built from
[`scripts/install.sh.in`](scripts/install.sh.in) and
[`metadata.sh`](metadata.sh).

Update with `sudo apt update && sudo apt upgrade`, then restart the app. After
you remove the package, the repository stays until you delete
`/etc/apt/sources.list.d/devlinger.list` and `/usr/share/keyrings/devlinger.gpg`.
If you installed the `v0.1.0` DEB, run the install command once to move to the
repository.

### Arch Linux and source

The AUR package is not published yet. Arch users can run
`scripts/build-aur.sh VERSION` with a released version, then `makepkg -si` in
`dist/aur`.

To build from source you need Go 1.27.3 or later:

```sh
go build -o devlinger . && ./devlinger
```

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

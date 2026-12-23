# Contributing

## Tests

```sh
dbus-run-session -- go test -race ./...
go vet ./...
```

The tray tests need their own session bus, which `dbus-run-session` provides.

Check that the DEB, RPM, and AUR packages install the same files (the first run
downloads nFPM):

```sh
scripts/test-package-layouts.sh
```

## Performance

`go test ./...` enforces allocation budgets for discovery and the menu. See
[benchmarks/README.md](benchmarks/README.md) for the budgets and how to raise
one, and [benchmarks/baseline.md](benchmarks/baseline.md) for the measured
values.

## Releases

Each push to `main` checks whether `VERSION` is a newer semantic version than
the published tags. If it is, the workflow runs verification, publishes the
signed APT repository to `gh-pages`, builds the DEB, RPM, and AppImage, and
uploads them with `SHA256SUMS` to the same GitHub Release. A push without a
version bump publishes nothing.

A release also needs a `<release>` entry for the new version in
[`packaging/linux/devlinger.metainfo.xml.in`](packaging/linux/devlinger.metainfo.xml.in).
`scripts/test-release.sh` fails without it.

The AUR package is published by hand after each release. Run
`scripts/build-aur.sh VERSION`, then on Arch, in a clone of the AUR repository:

```sh
cp /path/to/dev.linger/dist/aur/PKGBUILD .
makepkg --cleanbuild --syncdeps --install
namcap PKGBUILD devlinger-*.pkg.tar.zst
makepkg --printsrcinfo > .SRCINFO
```

Commit `PKGBUILD` and `.SRCINFO`, then push.

If a release fails, inspect and rerun **Publish Linux release** in GitHub
Actions. A retry is safe while the tag points to the same commit. Do not
casually change published tags, `gh-pages`, or the signing key. Existing
installations rely on them.

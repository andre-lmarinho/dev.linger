# DevLinger's identity: the single source for every script, template and
# workflow. internal/app compiles the AppID in and its test compares the two.
# The packaging/linux icon file name embeds the AppID: rename it with it.
APPID=io.github.devlinger.DevLinger
SUMMARY='Monitor and stop local development services from the Linux system tray'
MAINTAINER='DevLinger contributors'

REPO_URL=https://github.com/andre-lmarinho/dev.linger
PAGES_URL=https://andre-lmarinho.github.io/dev.linger

# Fingerprint of the APT repository signing key; the installer refuses any
# other key.
GPG_FINGERPRINT=A17FD32EBCB92EC0C06CBA8E1B2A90F1DB7748F8

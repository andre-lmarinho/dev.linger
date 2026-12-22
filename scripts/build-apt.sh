#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

version=$1
repo=$2
key=$3
passphrase_file=$4
mkdir -p "$repo/pool" "$repo/dists/stable/main/binary-amd64"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$root/scripts/build-binary.sh" "$tmp/devlinger"
"$root/scripts/build-deb.sh" \
  "$version" "$repo/pool/devlinger_${version}_amd64.deb" "$tmp/devlinger"
expand scripts/install.sh.in > "$repo/install.sh"
(
  cd "$repo"
  dpkg-scanpackages --multiversion pool /dev/null > dists/stable/main/binary-amd64/Packages
  gzip -n -9 -c dists/stable/main/binary-amd64/Packages > dists/stable/main/binary-amd64/Packages.gz
  apt-ftparchive -o APT::FTPArchive::Release::Origin=DevLinger \
    -o APT::FTPArchive::Release::Label=DevLinger \
    -o APT::FTPArchive::Release::Suite=stable \
    -o APT::FTPArchive::Release::Codename=stable \
    -o APT::FTPArchive::Release::Architectures=amd64 \
    -o APT::FTPArchive::Release::Components=main \
    release dists/stable > dists/stable/Release
  gpg --batch --yes --pinentry-mode loopback --passphrase-file "$passphrase_file" --local-user "$key" --clearsign -o dists/stable/InRelease dists/stable/Release
  gpg --batch --yes --pinentry-mode loopback --passphrase-file "$passphrase_file" --local-user "$key" --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release
  gpg --batch --export "$key" > devlinger.gpg
  touch .nojekyll
)

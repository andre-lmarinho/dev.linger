# Sourced by the other scripts: identity values, the repository root and the
# helpers they share.
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$root/metadata.sh"

semver='[0-9]+\.[0-9]+\.[0-9]+'

check_version() {
  if [[ ! "$1" =~ ^$semver$ ]]; then
    echo "Invalid version: $1" >&2
    exit 1
  fi
}

# expand TEMPLATE [NAME=VALUE]...
# Prints a template with each @NAME@ replaced: the metadata.sh values plus the
# given ones.
expand() {
  local template=$1 name pair
  shift
  local substitutions=()
  for name in APPID SUMMARY MAINTAINER DEPENDS RECOMMENDS REPO_URL PAGES_URL GPG_FINGERPRINT; do
    substitutions+=(-e "s|@$name@|${!name}|g")
  done
  for pair in "$@"; do
    substitutions+=(-e "s|@${pair%%=*}@|${pair#*=}|g")
  done
  sed "${substitutions[@]}" "$root/$template"
}

# Reads gpg --with-colons output and prints the primary key fingerprints.
fingerprints() {
  awk -F: '$1 == "pub" || $1 == "sec" { primary=1; next } primary && $1 == "fpr" { print $10; primary=0 }'
}

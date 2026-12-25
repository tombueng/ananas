#!/bin/bash
# Checks via manifest query only (nothing is downloaded) whether an image tag exists,
# and lists the platforms. Usage: registry-pruefen.sh <image:tag> ...   or
#   registry-pruefen.sh -t <image> [pattern]   (list tags, Hub/ghcr/quay only)
host_repo() { # image -> host repo
  local i=$1 host=registry-1.docker.io
  case "$i" in
    lscr.io/*) host=ghcr.io; i=${i#lscr.io/};;
    ghcr.io/*|quay.io/*|codeberg.org/*|docker.io/*|registry.gitlab.com/*) host=${i%%/*}; i=${i#*/};;
  esac
  [ "$host" = docker.io ] && host=registry-1.docker.io
  [[ "$i" == */* ]] || { [ "$host" = registry-1.docker.io ] && i=library/$i; }
  echo "$host $i"
}
token() { # host repo
  local host=$1 repo=$2 url
  case $host in
    registry-1.docker.io) url="https://auth.docker.io/token?service=registry.docker.io&scope=repository:$repo:pull";;
    ghcr.io) url="https://ghcr.io/token?scope=repository:$repo:pull";;
    quay.io) echo ""; return;;
    codeberg.org) url="https://codeberg.org/v2/token?service=container_registry&scope=repository:$repo:pull";;
    *) echo ""; return;;
  esac
  curl -fsS "$url" | jq -r '.token // .access_token'
}
if [ "$1" = "-t" ]; then
  read host repo <<<"$(host_repo "$2")"; tok=$(token $host $repo)
  curl -fsS -H "Authorization: Bearer $tok" "https://$host/v2/$repo/tags/list?n=1000" | jq -r '.tags[]' | grep -E "${3:-.}" | sort -V | tail -15
  exit
fi
for ref in "$@"; do
  img=${ref%:*}; tag=${ref##*:}
  read host repo <<<"$(host_repo "$img")"; tok=$(token $host $repo)
  out=$(curl -sS -H "Authorization: Bearer $tok" \
     -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
     "https://$host/v2/$repo/manifests/$tag")
  if echo "$out" | jq -e '.manifests' >/dev/null 2>&1; then
    echo "$ref: $(echo "$out" | jq -r '[.manifests[]|select(.platform.architecture!="unknown")|.platform.architecture+(if .platform.variant then "/"+.platform.variant else "" end)]|join(" ")')"
  elif echo "$out" | jq -e '.config' >/dev/null 2>&1; then
    echo "$ref: (einzelne Plattform, kein Index)"
  else echo "$ref: FEHLT ($(echo "$out"|head -c 120))"; fi
done

#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
upstream=${1:-"$root/../oma"}
revision=2656206f4e591e2406bb012f3d239b9666d7b5e3
dest="$root/engine/oma-brain/upstream"
archive=$(mktemp)
trap 'rm -f "$archive"' EXIT
git -C "$upstream" archive -o "$archive" "$revision:oma-brain-dsh"
mkdir -p "$dest"
tar -xf "$archive" -C "$dest"

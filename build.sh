#!/bin/sh
set -e
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$ROOT"

echo "building downonly..."
go build -ldflags="-s -w" -o downonly .

mkdir -p data/plugins
if [ -d plugins ]; then
  for dir in plugins/*/; do
    [ -d "$dir" ] || continue
    name=$(basename "$dir")
    [ "$name" = "*" ] && continue
    out="data/plugins/$name"
    if [ -f "${dir}go.mod" ] || find "$dir" -maxdepth 1 -name '*.go' | grep -q .; then
      echo "building plugin $name..."
      go build -ldflags="-s -w" -o "$out" "./$dir"
    elif [ -f "${dir}Makefile" ]; then
      echo "building plugin $name via Makefile..."
      make -C "$dir" PLUGIN_OUT="$ROOT/$out" PLUGIN_NAME="$name"
    elif [ -f "${dir}build.sh" ]; then
      echo "building plugin $name via build.sh..."
      PLUGIN_OUT="$ROOT/$out" PLUGIN_NAME="$name" sh "${dir}build.sh"
    fi
  done
fi

echo "done: $ROOT/downonly"

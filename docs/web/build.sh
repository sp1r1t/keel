#!/usr/bin/env bash
# Builds the documentation website: make docs.
# Usage: docs/web/build.sh <keel binary> <output folder>
set -euo pipefail
keel=$1 out=$2
web=$(dirname "$(readlink -f "$0")")
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT

"$keel" docs export "$src"
mkdir -p "$out"
cp "$web/pico.classless.min.css" "$out/"

while IFS=$'\t' read -r name title; do
  nav=""
  while IFS=$'\t' read -r n t; do
    current=""
    [[ $n == "$name" ]] && current=' aria-current="page"'
    nav+="<li><a href=\"$n.html\"$current>$t</a></li>"$'\n'
  done < "$src/nav.tsv"
  pandoc "$src/$name.md" --from markdown --to html5 --standalone \
    --template "$web/template.html" --lua-filter "$web/links.lua" \
    --variable nav="$nav" --variable name="$name" \
    --output "$out/$name.html"
done < "$src/nav.tsv"

first=$(head -n1 "$src/nav.tsv" | cut -f1)
cp "$out/$first.html" "$out/index.html"
echo "wrote $(wc -l < "$src/nav.tsv") pages to $out"

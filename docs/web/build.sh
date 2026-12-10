#!/usr/bin/env bash
# Builds the documentation website: make docs.
# Usage: docs/web/build.sh <keel binary> <output folder>
set -euo pipefail
keel=$1 out=$2
web=$(dirname "$(readlink -f "$0")")
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT

"$keel" docs export "$src"
"$keel" docs --json > "$src/search.json"
mkdir -p "$out"
cp "$web/pico.classless.min.css" "$web/keel.css" "$web/search.js" "$src/search.json" "$out/"
cp "$web/../../assets/logo.png" "$out/logo.png"

esc() { local s=${1//&/&amp;}; s=${s//</&lt;}; printf '%s' "${s//>/&gt;}"; }

mapfile -t names < <(cut -f1 "$src/nav.tsv")
mapfile -t titles < <(cut -f2 "$src/nav.tsv")
mapfile -t summaries < <(cut -f3 "$src/nav.tsv")
total=${#names[@]}

cards=""
for i in "${!names[@]}"; do
  ((i == 0)) && continue
  cards+="<a class=\"card\" href=\"${names[i]}.html\"><strong>$(esc "${titles[i]}")</strong><span>$(esc "${summaries[i]}")</span></a>"$'\n'
done

for i in "${!names[@]}"; do
  name=${names[i]}
  nav=""
  for j in "${!names[@]}"; do
    current=""
    ((i == j)) && current=' aria-current="page"'
    nav+="<li><a href=\"${names[j]}.html\"$current><span class=\"num\">$((j + 1))</span>$(esc "${titles[j]}")</a></li>"$'\n'
  done
  pager=""
  ((i > 0)) && pager+="<a class=\"prev\" href=\"${names[i-1]}.html\"><small>Previous</small>← $(esc "${titles[i-1]}")</a>"
  ((i < total - 1)) && pager+="<a class=\"next\" href=\"${names[i+1]}.html\"><small>Next</small>$(esc "${titles[i+1]}") →</a>"
  extra=()
  ((i == 0)) && extra=(--variable "cards=$cards")
  pandoc "$src/$name.md" --from markdown --to html5 --standalone \
    --template "$web/template.html" --lua-filter "$web/links.lua" \
    --variable nav="$nav" --variable name="$name" --variable pager="$pager" \
    --variable kicker="Topic $((i + 1)) of $total" "${extra[@]}" \
    --output "$out/$name.html"
done

cp "$out/${names[0]}.html" "$out/index.html"
echo "wrote $total pages to $out"

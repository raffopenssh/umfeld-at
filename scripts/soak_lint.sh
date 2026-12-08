#!/bin/bash
# soak_lint.sh — undefined names in the soak module (ne_glyph_soak.js) before a 10-minute run finds them one at a time.
# `node --check` only parses; a helper used in a section it was not defined in (settle vs sleep) throws at minute 8.
# Run after every edit of the soak; exit 1 with file:line on a hit. docs/ne-glyph.md §soak.
set -e; cd "$(dirname "$0")/.."; d=$(mktemp -d); trap 'rm -rf "$d"' EXIT
cp ne_glyph_soak.js "$d/soak.mjs"; cp scripts/lint/soak.eslint.config.mjs "$d/eslint.config.mjs"
cd "$d" && npx --yes eslint@9 -c eslint.config.mjs soak.mjs && echo "soak lint: clean"

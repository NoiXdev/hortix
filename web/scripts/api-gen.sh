#!/usr/bin/env bash
# Regenerates src/api/schema.d.ts from the hub's own OpenAPI document
# (`hortix openapi`, the document the hub serves at /api/openapi.json).
#
# The document goes to a temporary file of this run under web/.tmp, removed
# on exit, so concurrent runs cannot collide.
set -euo pipefail
cd "$(dirname "$0")/.."

tmp_dir=".tmp"
mkdir -p "$tmp_dir"
doc="$(mktemp "$tmp_dir/openapi.XXXXXX")"
trap 'rm -f "$doc"' EXIT

(cd .. && go run ./cmd/hortix openapi) > "$doc"
node_modules/.bin/openapi-typescript "$doc" -o src/api/schema.d.ts

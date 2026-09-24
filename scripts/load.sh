#!/usr/bin/env bash
# Simple load script. Requires hey: go install github.com/rakyll/hey@latest
set -euo pipefail
TARGET="${1:-http://127.0.0.1:8080/public/status}"
hey -n 20000 -c 200 -q 0 "$TARGET"

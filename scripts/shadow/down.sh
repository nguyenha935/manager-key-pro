#!/usr/bin/env bash
# Dừng và xoá bản bóng.
set -uo pipefail
ROOT="${SHADOW_ROOT:-/tmp/mkp-shadow}"
pkill -f "$ROOT/config.yaml" 2>/dev/null || true
sleep 2
rm -rf "$ROOT"
echo "đã dừng và xoá bản bóng"

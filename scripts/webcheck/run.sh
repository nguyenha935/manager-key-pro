#!/usr/bin/env bash
# Renders the two embedded pages in Node and asserts what they must show.
#
# Neither page has a build step or a test runner — they are single HTML files with an
# inline script, embedded into the .so. That is deliberate (one file to serve, nothing
# to install), but it means a typo inside a template string only surfaces when someone
# opens the page. This script extracts each page's script block and drives its render
# functions against fixtures, so a missing function or a broken string fails in CI.
#
# It checks rendering only. Nothing here talks to a database or a running CPA.
set -euo pipefail

cd "$(dirname "$0")/../.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

extract() {
	# The script block is the last one in the file and runs to </script>.
	python3 - "$1" "$2" <<'PY'
import io, re, sys
src, dest = sys.argv[1], sys.argv[2]
html = io.open(src, encoding='utf-8').read()
blocks = re.findall(r'<script>\n(.*?)</script>', html, re.S)
if not blocks:
    raise SystemExit('no <script> block in ' + src)
io.open(dest, 'w', encoding='utf-8').write(blocks[-1])
PY
}

extract internal/portal/web_index.html "$out/user_page.js"
extract internal/plugin/web/index.html "$out/admin_page.js"

node --check "$out/user_page.js"
node --check "$out/admin_page.js"

PAGE_JS="$out/user_page.js" node scripts/webcheck/user_page.js
PAGE_JS="$out/admin_page.js" PAGE_HTML="internal/plugin/web/index.html" node scripts/webcheck/admin_page.js

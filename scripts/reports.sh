#!/bin/sh
# Shows what people reported at /security, newest first. Usage: scripts/reports.sh
set -eu
cd "$(dirname "$0")/../cloud"
"${WRANGLER:-wrangler}" d1 execute revlock --remote --command "SELECT datetime(created_at,'unixepoch') AS at, reply_to, text FROM reports ORDER BY created_at DESC LIMIT 50"

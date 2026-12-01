#!/usr/bin/env bash
# Signed update catalogs replace the old embedded, unsigned component manifest.
# Release manifest.json is still generated for older clients.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
printf '{"schema":1,"components":{}}\n' > "$root/go/internal/component/manifest_builtin.json"

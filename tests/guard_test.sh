#!/usr/bin/env bash
# Confidentiality guard: no internal hosts, no literal secrets, no site config committed.
set -uo pipefail
cd "$(dirname "$0")/.."
rc=0
if git grep -nIiE --untracked 'unparallel|gitlab\.unparallel|registry\.gitlab|token=[A-Za-z0-9_-]{8,}|password=[^$&{"<\\[:space:]]' -- . ':!tests/guard_test.sh' ':!tests/test.env'; then
  echo "FAIL - internal reference or literal secret found (lines above)"; rc=1
else echo "ok   - no internal references or literal secrets"; fi
extra="$(git ls-files --cached --others --exclude-standard config | grep -vE '^config/(README\.md|\.gitkeep)$')"
if [ -n "$extra" ]; then echo "FAIL - site config must not be committed: $extra"; rc=1
else echo "ok   - config/ holds no site files"; fi
exit $rc

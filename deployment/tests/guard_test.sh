#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Confidentiality guard: no internal hosts, no literal secrets, no site config committed.
set -uo pipefail
cd "$(dirname "$0")/.."
rc=0
# Copyright notices of vendored MIT code (SPDX-FileCopyrightText) must be kept and are allowed.
# Periscope's code (../periscope) is checked too, with the internal names it once contained.
hits="$(git grep -nIiE --untracked 'unparallel|registry\.gitlab|iot-catalogue|10\.0\.200\.|token=[A-Za-z0-9_-]{8,}|password=[^$&{"<\\[:space:]]' -- . ../periscope ':!tests/' | grep -v 'SPDX-FileCopyrightText:')"
if [ -n "$hits" ]; then
  echo "$hits"; echo "FAIL - internal reference or literal secret found (lines above)"; rc=1
else echo "ok   - no internal references or literal secrets"; fi
extra="$(git ls-files --cached --others --exclude-standard config | grep -vE '^config/(README\.md|\.gitkeep)$')"
if [ -n "$extra" ]; then echo "FAIL - site config must not be committed: $extra"; rc=1
else echo "ok   - config/ holds no site files"; fi
exit $rc

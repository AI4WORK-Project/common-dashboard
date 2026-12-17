#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Assertion helpers for Compose tests. CI-only; users never need Bash.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
FAILS=0; PASSES=0

dc() { # dc <profiles> <compose args...>
  local profiles="$1"; shift
  COMPOSE_PROFILES="$profiles" docker compose --env-file .env.example --env-file tests/test.env "$@"
}
services() { # sorted service list, or "<config error: ...>" so assertions cannot pass on a broken stack
  local out; out="$(dc "$1" config --services 2>&1)" || { echo "<config error: $(echo "$out" | tail -1)>"; return; }
  echo "$out" | sort | tr '\n' ' ' | sed 's/ $//'
}
ok()   { PASSES=$((PASSES+1)); echo "ok   - $1"; }
fail() { FAILS=$((FAILS+1)); echo "FAIL - $1"; [ -n "${2:-}" ] && echo "       $2"; }

assert_services() { # exact, sorted
  local got; got="$(services "$1")"
  [ "$got" = "$2" ] && ok "profiles [$1] -> [$2]" || fail "profiles [$1] -> [$2]" "got [$got]"
}
assert_has_services() {
  local got; got=" $(services "$1") "
  for s in $2; do [[ "$got" == *" $s "* ]] || { fail "profiles [$1] include $s" "got [$got]"; return; }; done
  ok "profiles [$1] include [$2]"
}
assert_lacks_services() {
  local got; got=" $(services "$1") "
  for s in $2; do [[ "$got" == *" $s "* ]] && { fail "profiles [$1] exclude $s" "got [$got]"; return; }; done
  ok "profiles [$1] exclude [$2]"
}
assert_config_fails() { # <profiles> "<VAR=value ...>" <expected substring>
  local out rc
  out="$(env $2 bash -c "$(declare -f dc); dc '$1' config" 2>&1)"; rc=$?
  if [ $rc -ne 0 ] && [[ "$out" == *"$3"* ]]; then ok "[$1] with $2 fails: $3"
  else fail "[$1] with $2 fails: $3" "rc=$rc out=$(echo "$out" | tail -2)"; fi
}
assert_config_ok() { # <profiles> "<VAR=value ...>"
  local out rc
  out="$(env $2 bash -c "$(declare -f dc); dc '$1' config --services" 2>&1)"; rc=$?
  [ $rc -eq 0 ] && ok "[$1] with $2 is valid" || fail "[$1] with $2 is valid" "$(echo "$out" | tail -1)"
}
assert_rendered_contains() { # <profiles> <fixed string>, matched against single-line JSON output
  local out; out="$(dc "$1" config --format json 2>&1)"
  [[ "$out" == *"$2"* ]] && ok "[$1] renders: $2" || fail "[$1] renders: $2"
}
assert_rendered_contains_with() { # <profiles> "<VAR=value ...>" <fixed string>
  local out; out="$(env $2 bash -c "$(declare -f dc); dc '$1' config --format json" 2>&1)"
  [[ "$out" == *"$3"* ]] && ok "[$1] with $2 renders: $3" || fail "[$1] with $2 renders: $3"
}
finish() { echo "# $PASSES passed, $FAILS failed"; [ $FAILS -eq 0 ]; }

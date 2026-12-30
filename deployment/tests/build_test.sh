#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Static checks of scripts/build-images.sh: --dry-run prints the plan, nothing is cloned or built.
source "$(dirname "$0")/lib.sh"
B=scripts/build-images.sh
# Every *_REF is given, so the dry run never asks GitHub which tags exist.
REFS=(SWS_REF=v1.2.0 SWS_ADAPTER_REF=v0.1.0 SEMBUS_REF=v1.1.0 CONTEXT_AWARENESS_REF=main
      LTA_SHARP_REF=v1.0 LTA_ARCH_REF=main LOGISTICS_SCHEDULER_REF=v1.0.0
      MANUFACTURING_SCHEDULER_REF=v1.0.0 HEALTHCARE_SCHEDULER_REF=v1.0.0)
# The same settings Compose gets in these tests; the first value of a key wins, so overrides go first.
ENVS="$(mktemp)"; cat tests/test.env .env.example > "$ENVS"; trap 'rm -f "$ENVS"' EXIT
dry() { env "${REFS[@]}" ENV_FILE="$ENVS" bash "$B" --dry-run "$@" 2>&1; }
has() { [[ "$2" == *"$3"* ]] && ok "$1" || fail "$1" "missing: $3"$'\n'"$2"; }
lacks() { [[ "$2" != *"$3"* ]] && ok "$1" || fail "$1" "unexpected: $3"; }

[ -x "$B" ] && ok "build script is executable" || fail "build script is executable"

out="$(dry sws)"
has "sws: fetches the requested ref" "$out" "/sliding-work-sharing v1.2.0"
has "sws: built as amd64, like the Compose file pins it" "$out" "--platform linux/amd64"
has "sws: jar built with Maven first" "$out" "mvn -B -DskipTests package"

# The image each component is built as must be the one Compose runs.
for c in sws sws-adapter semantic-bus context-awareness lta-sharp logistics-scheduler manufacturing-scheduler healthcare-scheduler; do
  img="$(GITHUB_PACKAGES_TOKEN=x GITHUB_PACKAGES_USER=u dry "$c" | sed -n 's/^image: //p')"
  [ -n "$img" ] && grep -q "\"image\": \"$img\"" <<<"$(dc "$c" config --format json 2>&1)" \
    && ok "$c: builds the image Compose uses ($img)" || fail "$c: builds the image Compose uses" "built [$img]"
done

out="$(dry sws-bus-bridge)"
has "sws-bus-bridge: built from this repository" "$out" "docker build -t ghcr.io/ai4work-project/sws-bus-bridge:1.0.1 components/sws-bus-bridge"
lacks "sws-bus-bridge: nothing fetched" "$out" "git -C"
img="$(dry sws-bus-bridge | sed -n 's/^image: //p')"
grep -q "\"image\": \"$img\"" <<<"$(dc sws-bus-bridge config --format json 2>&1)" \
  && ok "sws-bus-bridge: builds the image Compose uses ($img)" || fail "sws-bus-bridge: builds the image Compose uses" "built [$img]"

out="$(dry periscope)"
has "periscope: built from this repository's periscope folder" "$out" "docker build -t ghcr.io/ai4work-project/periscope:local ../periscope"
lacks "periscope: nothing fetched" "$out" "git -C"

for c in lta-arch logistics-scheduler manufacturing-scheduler healthcare-scheduler; do
  has "$c: built as amd64 (its dependencies are amd64-only)" "$(dry "$c")" "--platform linux/amd64"
done

out="$(dry lta-sharp)"
has "lta-sharp: downloads the release's image" "$out" "/lta-sharp/releases/download/v1.0/sharp-planner.tar.gz"
has "lta-sharp: gives it the name Compose uses" "$out" "docker tag sharp-planner:1.0 ghcr.io/ai4work-project/lta-sharp:"
out="$(dry lta-arch)"
has "lta-arch: fetches EvoChecker" "$out" "submodule update --init"
rendered="$(dc lta-arch config --format json 2>&1)"
for img in $(sed -n 's/^image: //p' <<<"$out"); do
  grep -q "\"image\": \"$img\"" <<<"$rendered" && ok "lta-arch: builds an image Compose uses ($img)" || fail "lta-arch: builds an image Compose uses" "built [$img]"
done
[ "$(grep -c '^image: ' <<<"$out")" -eq 2 ] && ok "lta-arch: planner and adaptation" || fail "lta-arch: planner and adaptation" "$out"

out="$(dry sws-adapter)"
has "sws-adapter also builds SWS, which it needs" "$out" "image: ghcr.io/ai4work-project/sliding-work-sharing:"

out="$(GITHUB_PACKAGES_TOKEN=x GITHUB_PACKAGES_USER=u dry context-awareness)"
has "context-awareness: Jib runs in the module that declares it" "$out" "-f context-extraction/pom.xml jib:buildTar"
has "context-awareness: loaded into Docker" "$out" "docker load"

out="$(GITHUB_PACKAGES_TOKEN= dry context-awareness)"; rc=$?
[ $rc -ne 0 ] && ok "context-awareness without a packages token is refused" || fail "context-awareness without a packages token is refused"
has "context-awareness: says which token it needs" "$out" "read:packages"
out="$(GITHUB_PACKAGES_TOKEN=secret-value GITHUB_PACKAGES_USER=someone dry context-awareness)"
has "context-awareness: token handed to Maven by name" "$out" "-e GITHUB_PACKAGES_TOKEN"
lacks "context-awareness: token value never printed" "$out" "secret-value"

out="$(WHATIF_REF=main dry what-if-tool)"
has "what-if-tool: builds the UI from its folder" "$out" "/what_if_tool/ui"
has "what-if-tool: web app built to static files" "$out" "components/what-if-tool/ui.Dockerfile"
has "what-if-tool: adds the database setup to the backend" "$out" "--build-context ai4work="
for img in what-if-tool-ui what-if-tool-backend; do
  has "what-if-tool: builds $img" "$out" "image: ghcr.io/ai4work-project/$img:"
done

out="$(dry nonsense)"; rc=$?
[ $rc -ne 0 ] && ok "unknown component is refused" || fail "unknown component is refused"
has "unknown component lists the valid ones" "$out" "sws-adapter"

out="$(SWS_TAG=PENDING dry sws)"; rc=$?
[ $rc -ne 0 ] && ok "a PENDING tag is refused" || fail "a PENDING tag is refused"
has "a PENDING tag says what to set" "$out" "set SWS_TAG"

out="$(env "${REFS[@]}" ENV_FILE="$ENVS" COMPOSE_PROFILES=lta-arch bash "$B" --dry-run 2>&1)"
has "no arguments: builds the components in COMPOSE_PROFILES" "$out" "image: ghcr.io/ai4work-project/lta-arch:"
lacks "no arguments: nothing else" "$out" "sliding-work-sharing"

finish

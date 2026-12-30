#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
#
# Build the AI4Work component images from their source code, for when a published
# image is missing or cannot be pulled. Each image gets the exact name and tag that
# Docker Compose uses, so `docker compose up` then runs it without pulling.
#
#   scripts/build-images.sh [--dry-run] [component ...]
#
# With no component, builds the ones listed in COMPOSE_PROFILES. Settings come from the
# environment first, then from .env (or the file named by ENV_FILE):
#   <X>_TAG          image tag to build (the same setting Compose uses; PERISCOPE_TAG defaults to local)
#   <X>_REF          git tag, branch or commit to build (default: tag v<X>_TAG or <X>_TAG)
#   SOURCE_BASE_URL  where the repositories live (default https://github.com/AI4WORK-Project)
#   BUILD_DIR        where sources are fetched (default ./.build-src)
#   GITHUB_PACKAGES_USER, GITHUB_PACKAGES_TOKEN
#                    context-awareness only: a GitHub login with read:packages
set -euo pipefail
cd "$(dirname "$0")/.."

DRY=0
[ "${1:-}" = "--dry-run" ] && { DRY=1; shift; }

# Load KEY=VALUE lines from the env file without overriding the environment.
ENV_FILE="${ENV_FILE:-.env}"
if [ -f "$ENV_FILE" ]; then
  while IFS='=' read -r key value; do
    [[ "$key" =~ ^[A-Z_][A-Z0-9_]*$ ]] || continue
    [ -n "${!key+x}" ] || export "$key=$value"
  done < <(tr -d '\r' < "$ENV_FILE")
fi
SOURCE_BASE_URL="${SOURCE_BASE_URL:-https://github.com/AI4WORK-Project}"
BUILD_DIR="${BUILD_DIR:-./.build-src}"
REGISTRY=ghcr.io/ai4work-project
COMPONENTS="sws sws-adapter sws-bus-bridge semantic-bus context-awareness lta-sharp lta-arch what-if-tool periscope logistics-scheduler manufacturing-scheduler healthcare-scheduler"

run() { echo "+ $*" >&2; [ $DRY -eq 1 ] || "$@"; }   # progress on stderr; stdout carries results
die() { echo "build-images: $*" >&2; exit 1; }

# tag_of <PREFIX>: the image tag, refusing an unset or PENDING one.
tag_of() {
  local v="${1}_TAG" t; t="${!v:-}"
  [ -n "$t" ] && [ "$t" != PENDING ] || die "set ${1}_TAG in $ENV_FILE to the tag to build (e.g. local), and optionally ${1}_REF to the git tag, branch or commit"
  echo "$t"
}

# fetch <repo> <PREFIX> <tag>: get the source at the right ref into $BUILD_DIR/<repo>; prints the folder.
fetch() {
  local repo="$1" refvar="${2}_REF" tag="$3" url="$SOURCE_BASE_URL/$1" dir="$BUILD_DIR/$1" ref
  ref="${!refvar:-}"
  if [ -z "$ref" ]; then
    for candidate in "v$tag" "$tag"; do
      git ls-remote --exit-code --tags "$url" "refs/tags/$candidate" >/dev/null 2>&1 && { ref="$candidate"; break; }
    done
    [ -n "$ref" ] || die "$repo has no git tag v$tag or $tag (or cannot be read: is it public, or are you logged in to git?). Set ${2}_REF to a tag, branch or commit"
  fi
  run mkdir -p "$dir"
  [ -d "$dir/.git" ] || run git -C "$dir" init -q >&2
  run git -C "$dir" fetch --depth 1 "$url" "$ref" >&2 || die "cannot fetch $ref from $url"
  run git -C "$dir" checkout -q --force FETCH_HEAD >&2
  echo "$dir"
}

# maven <image> <dir> <args...>: run Maven in a container, with a shared download cache.
# MAVEN_EXTRA (array) adds docker run options, e.g. the GitHub Packages login.
MAVEN_EXTRA=()
maven() {
  local image="$1" dir="$2"; shift 2
  run docker run --rm -v "$(cd "$dir" 2>/dev/null && pwd || echo "$dir"):/src" -w /src \
    -v ai4work-maven-cache:/root/.m2 ${MAVEN_EXTRA[@]+"${MAVEN_EXTRA[@]}"} "$image" mvn "$@"
}

announce() { echo "image: $1"; }

build_sws() {
  local tag img dir jar; tag="$(tag_of SWS)"; img="$REGISTRY/sliding-work-sharing:$tag"; announce "$img"
  dir="$(fetch sliding-work-sharing SWS "$tag")"
  maven maven:3.9-eclipse-temurin-25 "$dir" -B -DskipTests package
  jar="$( [ $DRY -eq 1 ] && echo "sliding-work-sharing-$tag.jar" || basename "$(ls "$dir"/target/sliding-work-sharing-*.jar | grep -v original | head -1)")"
  local version="${jar#sliding-work-sharing-}"; version="${version%.jar}"
  run docker build --platform linux/amd64 --build-arg "SWS_VERSION=$version" -t "$img" "$dir"
}

build_sws_adapter() {
  build_sws
  local tag img dir; tag="$(tag_of SWS_ADAPTER)"; img="$REGISTRY/pilot-to-sws-adapter:$tag"; announce "$img"
  dir="$(fetch pilot-to-sws-adapter SWS_ADAPTER "$tag")"
  maven maven:3.9-eclipse-temurin-25 "$dir" -B -DskipTests package
  run docker build -t "$img" "$dir"
}

build_semantic_bus() {
  local tag img dir; tag="$(tag_of SEMBUS)"; img="$REGISTRY/ai4work-semantic-bus-pipeline:$tag"; announce "$img"
  dir="$(fetch semantic-message-bus SEMBUS "$tag")"
  run docker build --build-arg "PIPELINE_VERSION=$tag" -t "$img" "$dir"
}

build_context_awareness() {
  local tag img dir; tag="$(tag_of CONTEXT_AWARENESS)"; img="$REGISTRY/context-awareness/context-extraction:$tag"; announce "$img"
  # Its libraries come from GitHub Packages, which needs a token even for public packages.
  [ -n "${GITHUB_PACKAGES_TOKEN:-}" ] && [ -n "${GITHUB_PACKAGES_USER:-}" ] || die "context-awareness needs libraries from GitHub Packages, which always asks for a login. Set GITHUB_PACKAGES_USER to your GitHub user name and GITHUB_PACKAGES_TOKEN to a token with the read:packages permission (GitHub > Settings > Developer settings > Personal access tokens)"
  dir="$(fetch context-awareness CONTEXT_AWARENESS "$tag")"
  # Maven reads the login from the environment; the token is passed by name and never written to disk.
  local settings; settings="$(mktemp)"
  printf '%s\n' '<settings><servers><server><id>github</id>' \
    '<username>${env.GITHUB_PACKAGES_USER}</username><password>${env.GITHUB_PACKAGES_TOKEN}</password>' \
    '</server></servers></settings>' > "$settings"
  chmod a+r "$settings"
  MAVEN_EXTRA=(-e GITHUB_PACKAGES_USER -e GITHUB_PACKAGES_TOKEN -v "$settings:/root/.m2/settings.xml:ro")
  # Jib builds the image without Docker; it is written as a tar and loaded.
  maven maven:3.9-eclipse-temurin-11 "$dir" -B -DskipTests -pl context-extraction -am install
  maven maven:3.9-eclipse-temurin-11 "$dir" -B -f context-extraction/pom.xml jib:buildTar "-Djib.to.image=$img"
  MAVEN_EXTRA=(); rm -f "$settings"
  run docker load -i "$dir/context-extraction/target/jib-image.tar"
}

build_lta_sharp() {
  local tag img dir; tag="$(tag_of LTA_SHARP)"; img="$REGISTRY/lta-sharp:$tag"; announce "$img"
  # Its repository has no source: each release carries the image as a file (sharp-planner:<tag>).
  local ref="${LTA_SHARP_REF:-v$tag}"; dir="$BUILD_DIR/lta-sharp-$ref"
  run mkdir -p "$dir"
  run curl -fL --retry 3 -o "$dir/sharp-planner.tar.gz" "https://github.com/AI4WORK-Project/lta-sharp/releases/download/$ref/sharp-planner.tar.gz" >&2 \
    || die "cannot download LTA-SHARP release $ref"
  run docker load -i "$dir/sharp-planner.tar.gz"
  run docker tag "sharp-planner:${ref#v}" "$img"
}

build_lta_arch() {
  local tag planner adaptation dir; tag="$(tag_of LTA_ARCH)"
  planner="$REGISTRY/lta-arch:$tag"; adaptation="$REGISTRY/lta-arch-adaptation:$tag"
  dir="$(fetch lta-arch LTA_ARCH "$tag")"
  run git -C "$dir" submodule update --init --depth 1 >&2 || die "cannot fetch EvoChecker, which the ARCH planner needs"
  announce "$planner"
  run docker build --platform linux/amd64 -t "$planner" "$dir/ARCH_planner"   # EvoChecker's libraries are amd64
  announce "$adaptation"
  run docker build --platform linux/amd64 -t "$adaptation" "$dir/ARCH_adaptation"
}

# The bridge's source is in this repository (components/sws-bus-bridge): nothing to fetch.
build_sws_bus_bridge() {
  local tag img; tag="$(tag_of SWS_BUS_BRIDGE)"; img="$REGISTRY/sws-bus-bridge:$tag"; announce "$img"
  run docker build -t "$img" components/sws-bus-bridge
}

# build_scheduler <repo>: the schedulers' own Dockerfile, amd64 like their published images.
# Settings are prefixed with the name in capitals, e.g. LOGISTICS_SCHEDULER_TAG.
build_scheduler() {
  local p tag img dir; p="$(tr 'a-z-' 'A-Z_' <<<"$1")"; tag="$(tag_of "$p")"; img="$REGISTRY/$1:$tag"; announce "$img"
  dir="$(fetch "$1" "$p" "$tag")"
  run docker build --platform linux/amd64 -t "$img" "$dir"
}
build_logistics_scheduler() { build_scheduler logistics-scheduler; }
build_manufacturing_scheduler() { build_scheduler manufacturing-scheduler; }
build_healthcare_scheduler() { build_scheduler healthcare-scheduler; }

# Periscope's source is in this repository (../periscope): nothing to fetch.
build_periscope() {
  local img="$REGISTRY/periscope:${PERISCOPE_TAG:-local}"; announce "$img"
  run docker build -t "$img" ../periscope
}

build_what_if_tool() {
  local tag ui api dir; tag="$(tag_of WHATIF)"
  ui="$REGISTRY/what-if-tool-ui:$tag"; api="$REGISTRY/what-if-tool-backend:$tag"
  dir="$(fetch what_if_tool WHATIF "$tag")"
  announce "$ui"
  # The UI as its repository builds it, then built to static files served by nginx.
  run docker build -t "ai4work-build/what-if-tool-ui-base:$tag" "$dir/ui"
  run docker build -f components/what-if-tool/ui.Dockerfile --build-context ai4work=components/what-if-tool \
    --build-arg "BASE=ai4work-build/what-if-tool-ui-base:$tag" -t "$ui" "$dir/ui"
  announce "$api"
  # The backend as its repository builds it, then the database setup and start step on top.
  run docker build -t "ai4work-build/what-if-tool-backend-base:$tag" "$dir/backend"
  run docker build -f components/what-if-tool/backend.Dockerfile --build-context ai4work=components/what-if-tool \
    --build-arg "BASE=ai4work-build/what-if-tool-backend-base:$tag" -t "$api" "$dir"
}

wanted="$*"
[ -n "$wanted" ] || wanted="$(echo "${COMPOSE_PROFILES:-}" | tr ',' ' ')"
[ -n "$wanted" ] || die "name the components to build, or set COMPOSE_PROFILES. Components: $COMPONENTS"
for c in $wanted; do
  [[ " $COMPONENTS " == *" $c "* ]] || die "unknown component '$c'. Components: $COMPONENTS"
done
for c in $wanted; do
  echo "== $c"
  "build_${c//-/_}"
done
echo "Done. Start the stack as usual: docker compose up -d"

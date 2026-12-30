<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Building images from source

Normally Docker Compose pulls each component's published image. If an image is not
published, or you cannot pull it, build it yourself from the component's source code
with `scripts/build-images.sh`. It builds each image under the exact name and tag that
Compose uses, so `docker compose up -d` afterwards runs your build instead of pulling.

## What you need

- Docker, as for the rest of the deployment. The Java components are compiled inside a
  Maven container, so you don't need Java or Maven installed.
- Git and Bash. On Windows, run the script from WSL or Git Bash.
- Read access to each component's repository. Sliding work sharing, the semantic bus,
  context awareness, LTA-SHARP, ARCH and the what-if tool are public. The adapter may still
  be private: for it, be logged in to git with an account that can see them (for
  example with `gh auth login`, or an SSH key and `SOURCE_BASE_URL` set to
  `git@github.com:AI4WORK-Project`).
- Time and disk: the first build downloads build tools and dependencies (a few GB).
  Later builds reuse the `ai4work-maven-cache` Docker volume.

## Build

From the `deployment` folder, with your `.env` ready:

```bash
scripts/build-images.sh
```

With no arguments it builds the components in `COMPOSE_PROFILES`. To build only some,
name them:

```bash
scripts/build-images.sh sws lta-arch
```

Use `--dry-run` first to see what it would fetch and build, without doing it.

Then start the stack as usual: `docker compose up -d`.

## Which version gets built

| Setting in `.env` | Meaning |
|---|---|
| `<X>_TAG` (e.g. `SWS_TAG`) | The image tag to build, the same setting Compose uses. A `PENDING` tag must be changed first, e.g. to `local` |
| `<X>_REF` (e.g. `SWS_REF`) | Optional. The git tag, branch or commit to build. Without it, the script uses the git tag `v<tag>` or `<tag>` |
| `SOURCE_BASE_URL` | Optional. Where the repositories live (default `https://github.com/AI4WORK-Project`); set it to use a mirror |
| `BUILD_DIR` | Optional. Where sources are downloaded (default `.build-src`, ignored by git) |
| `GITHUB_PACKAGES_USER`, `GITHUB_PACKAGES_TOKEN` | context-awareness only. Your GitHub user name and a token with only the `read:packages` permission: its libraries come from GitHub Packages, which asks for a login even for public packages. Set them in your shell rather than in `.env` |

The prefixes are `SWS`, `SWS_ADAPTER`, `SEMBUS`, `CONTEXT_AWARENESS`, `LTA_SHARP`,
`LTA_ARCH` and `WHATIF`. For components whose repository has no release tags yet (context-awareness,
LTA-ARCH), set `<X>_TAG=local` and `<X>_REF=main`, or the commit you want (the ones tested
with this kit are in [versions.md](versions.md)).

## Per component

| Component | Built from | Notes |
|---|---|---|
| `sws` | sliding-work-sharing | Maven, then its Dockerfile. Built for amd64, like the published image; slow on Apple Silicon (emulation) |
| `sws-adapter` | pilot-to-sws-adapter | Also builds `sws`, which it needs |
| `sws-bus-bridge` | `components/sws-bus-bridge` in this repository | Its Dockerfile, nothing downloaded. Compose also builds it by itself when the image is missing. Tag from `SWS_BUS_BRIDGE_TAG` |
| `semantic-bus` | semantic-message-bus | Its Dockerfile compiles everything |
| `context-awareness` | context-awareness | Maven with Jib, which writes the image as a file that is then loaded into Docker. Needs the GitHub Packages login above |
| `lta-sharp` | the release files of lta-sharp | Not compiled: the release carries the ready image (162 MB), which the script downloads, loads and renames. `LTA_SHARP_REF` is a release, e.g. `v1.0`. amd64 only. The source of its PRISM version is a separate file of the same release |
| `lta-arch` | lta-arch | Two images from its Dockerfiles: the planner (with EvoChecker, fetched from its own public repository) and the adaptation service. Built for amd64, as EvoChecker's libraries are; slow on Apple Silicon (emulation) |
| `logistics-scheduler`, `manufacturing-scheduler`, `healthcare-scheduler` | the repository of the same name | Its Dockerfile, built for amd64 like the published image. Their images are public, so you only need this without internet access to GitHub's registry |
| `periscope` | `periscope/` in this repository | Its Dockerfile, nothing downloaded. Kubernetes only. Needed only if you cannot pull the published image or changed the code: push yours to a registry your cluster can pull from ([kubernetes.md](kubernetes.md#periscope)). Tag from `PERISCOPE_TAG`, default `local` |
| `what-if-tool` | what_if_tool | Two images, each starting from its folder's Dockerfile: the web app is then built into static files served by nginx, and the backend gets the database schema and start step. Both additions are in `components/what-if-tool/`. Prefix `WHATIF`; the repository's git tags are `1.0`, `1.1`, … |

## Building on one machine, running on another

An image built on an amd64 machine runs on any amd64 machine, and on Apple Silicon under
emulation. To move it without a registry:

```bash
docker save ghcr.io/ai4work-project/context-awareness/context-extraction:local -o context-awareness.tar
docker load -i context-awareness.tar
```

## On Kubernetes

The cluster cannot see images on your machine. Push your builds to a registry the cluster
can pull from, and point the chart at it:

```bash
docker tag ghcr.io/ai4work-project/lta-arch:local <your-registry>/lta-arch:local
docker push <your-registry>/lta-arch:local
docker tag ghcr.io/ai4work-project/lta-arch-adaptation:local <your-registry>/lta-arch-adaptation:local
docker push <your-registry>/lta-arch-adaptation:local
```

Then set `ltaArch.image.repository` and `ltaArch.image.tag` in your values file (and the
same for each component you built).

<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Images and access

By default the deployment pulls the images each component team publishes to the GitHub
Container Registry (`ghcr.io/ai4work-project/...`). If an image is not published or you
cannot pull it, build it from source instead: see [building-images.md](building-images.md).

## Which images need a login

A public repository does not make its image public: each image has its own visibility.

| Image | Pull without a login |
|---|---|
| Sliding work sharing; logistics, manufacturing and healthcare schedulers | yes |
| Bus-to-SWS bridge | yes |
| Periscope | published from kit release v1.0.1; until then [build it](building-images.md) |
| Pilot-to-SWS adapter, semantic bus, context awareness, ARCH, what-if tool | no |
| LTA-SHARP | not in a registry: [load it](components/lta-sharp.md#first-start) from its release, which needs no login |

For the others you need a GitHub account that can see them, and a personal access token
with only the **`read:packages`** permission (GitHub → Settings → Developer settings →
Personal access tokens).

Docker Compose:

```bash
docker login ghcr.io -u <your GitHub user name>
```

Paste the token when asked for the password. Docker remembers it.

Kubernetes: create a pull secret and add it to every component that needs one, in your
values file (`<component>.imagePullSecrets: [{name: ghcr-pull}]`, and
`semanticBus.imagePullSecrets`).

```bash
kubectl -n ai4work create secret docker-registry ghcr-pull --docker-server=ghcr.io --docker-username=<your GitHub user name> --docker-password=<token>
```

When a team makes its image public, that image needs no login any more.

## Shared services

Kafka (`apache/kafka`), RabbitMQ (`rabbitmq`), Postgres (`postgres`), nginx and Alpine
come from Docker Hub and need no login.

<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Images and access

By default the deployment pulls the images each component team publishes to the GitHub
Container Registry (`ghcr.io/ai4work-project/...`). If an image is not published or you
cannot pull it, build it from source instead: see [building-images.md](building-images.md).

## While the images are private

Until the AI4Work repositories and their images are public, pulling needs a GitHub
account that can see them, and a personal access token with only the
**`read:packages`** permission (GitHub → Settings → Developer settings → Personal access
tokens).

Docker Compose:

```bash
docker login ghcr.io -u <your GitHub user name>
```

Paste the token when asked for the password. Docker remembers it.

Kubernetes: create a pull secret and add it to every component in your values file
(`<component>.imagePullSecrets: [{name: ghcr-pull}]`, and `semanticBus.imagePullSecrets`).

```bash
kubectl -n ai4work create secret docker-registry ghcr-pull --docker-server=ghcr.io --docker-username=<your GitHub user name> --docker-password=<token>
```

Once the images are public, no login is needed.

## Shared services

Kafka (`apache/kafka`), RabbitMQ (`rabbitmq`), Postgres (`postgres`), nginx and Alpine
come from Docker Hub and need no login.

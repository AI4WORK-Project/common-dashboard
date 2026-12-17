<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Upgrading

## Docker Compose

1. Get the newer version of this repository (`git pull`). Your `.env` and `config/`
   are not touched.
2. Compare `.env.example` with your `.env` and copy over any new settings. New tags are
   in `.env.example`; to upgrade one component only, change its `*_TAG` in `.env`.
3. Pull and restart:

```bash
docker compose pull
```

```bash
docker compose up -d
```

Data is kept in named volumes (`kafka-data`, `rabbitmq-data`, `postgres-data`,
`lta-sharp-uploads`). `docker compose down` keeps them; only `docker compose down -v`
deletes them.

## Kubernetes

```bash
helm upgrade ai4work charts/ai4work -n ai4work -f ~/ai4work/my-values.yaml
```

Kafka topics are re-checked after every upgrade; existing topics are left alone.
Persistent volumes are kept.

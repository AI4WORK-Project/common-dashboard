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
`lta-sharp-uploads`, `lta-arch-data`, `lta-arch-logs`). `docker compose down` keeps them; only `docker compose down -v`
deletes them.

### From kit v1.0.0

ARCH is now two services. In `.env`, add `LTA_ARCH_ADAPTATION_PORT=8007`, and build its images
again ([lta-arch.md](components/lta-arch.md#first-start)). LTA-SHARP is now released: set
`LTA_SHARP_TAG=1.0`, remove `LTA_SHARP_REF` and load it
([lta-sharp.md](components/lta-sharp.md#first-start)).

## Kubernetes

```bash
helm upgrade ai4work charts/ai4work -n ai4work -f ~/ai4work/my-values.yaml
```

Kafka topics are re-checked after every upgrade; existing topics are left alone.
Persistent volumes are kept.

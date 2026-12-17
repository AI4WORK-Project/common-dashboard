<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Versions

Image tags are pinned in `.env.example` (Compose) and `charts/ai4work/values.yaml`
(Kubernetes). This repository never uses `latest`.

## Tested together

| Component | Version | Status |
|---|---|---|
| Sliding Work Sharing | 1.2.0 | started and answered a sliding decision with the bundled sample |
| Pilot-to-SWS adapter | 1.0.0-pre.1 | configuration checked; image not pullable without access |
| Semantic message bus | — | no released image yet (`PENDING`) |
| Context awareness | — | only an unversioned image exists (`PENDING`) |
| LTA-SHARP | — | no image yet (`PENDING`) |
| ARCH | — | no image yet (`PENDING`) |
| What-if tool | — | no image yet (`PENDING`) |
| Kafka | apache/kafka 4.3.2 | started; topics created; login checked |
| RabbitMQ | 4.2.1-management-alpine | started healthy |
| Postgres | 18.1 | started healthy |

## When a component publishes an image

1. Set its tag in `.env.example` and `charts/ai4work/values.yaml`.
2. Run the checks in `tests/` and a real start (`tests/smoke_test.sh`).
3. Update this table and the README status column.

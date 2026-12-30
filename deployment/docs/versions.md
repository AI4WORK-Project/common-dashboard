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
| Pilot-to-SWS adapter | 0.1.0 | released 2026-12-14 (newer than 1.0.0-pre.1, despite the number); port and scenario names checked against the release; not started here: the image needs access |
| Bus-to-SWS bridge | 1.0.1 | part of this kit and tagged with its version (no change since 1.0.0); image published when the kit is tagged v1.0.1; checked end to end with SWS 1.2.0 (agriculture) in the smoke test |
| Semantic message bus | 1.1.0 | released 2026-12-21: adds the agriculture route (off by default) and `SEMBUS_ENABLE_ROUTES`; checked here end to end with the bridge and SWS in the smoke test |
| Context awareness | — | only an unversioned image exists (`PENDING`) |
| LTA-SHARP | — | no image yet (`PENDING`) |
| ARCH | — | no image yet (`PENDING`) |
| What-if tool | — | no image yet (`PENDING`) |
| Logistics scheduler | 1.0.0 | released 2026-12-16; public image |
| Manufacturing scheduler | 1.0.0 | released 2026-12-16; public image |
| Healthcare scheduler | 1.0.0 | released 2026-12-16; public image |
| Periscope (Kubernetes only) | 0.1.0 | built from source in this repository (`scripts/build-images.sh periscope`) and installed on a local cluster; image published from kit release v1.0.1 |
| Kafka | apache/kafka 4.3.2 | started; topics created; login checked |
| RabbitMQ | 4.2.1-management-alpine | started healthy |
| Postgres | 18.1 | started healthy |

## When a component publishes an image

1. Set its tag in `.env.example` and `charts/ai4work/values.yaml`.
2. Run the checks in `tests/` and a real start (`tests/smoke_test.sh`).
3. Update this table.

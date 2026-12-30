<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# ARCH planner

Adaptive Robot–Human Collaboration: makes verified task plans for people and robots, adapts
them while the mission runs, and explains them. It runs as two services that share a data folder:

| | Planner | Adaptation |
|---|---|---|
| Does | plans a mission, checks its chance of success, explains it; web page | keeps track of each mission and adapts its plan when something changes |
| Service | `lta-arch` | `lta-arch-adaptation` |
| Image | `ghcr.io/ai4work-project/lta-arch:<LTA_ARCH_TAG>` | `ghcr.io/ai4work-project/lta-arch-adaptation:<LTA_ARCH_TAG>` |
| Address | http://localhost:8002 (`LTA_ARCH_PORT`), API at `/docs` | http://localhost:8007/docs (`LTA_ARCH_ADAPTATION_PORT`) |
| Through the [gateway](../gateway.md) | http://lta-arch.localhost:8088 | http://lta-arch-adaptation.localhost:8088/docs |

The profile `lta-arch` starts both. Missions and plans are kept in the `lta-arch-data` volume,
and the log of every change in `lta-arch-logs`.

## First start

No image is published yet: build both from source first. In `.env`:

```dotenv
LTA_ARCH_TAG=local
LTA_ARCH_REF=83ff8974fc54b1fa105fd95cc237468efa01a9db
```

`LTA_ARCH_REF` is the version tested with this kit; `main` gives the latest.

```bash
scripts/build-images.sh lta-arch
```

## Plan a mission through the API

1. Save the mission in the shared data folder, on the planner's web page or with its API
   (`PUT /api/missions/file`), for example as `demo/planning_problem.json`. ARCH has
   [example missions](https://github.com/AI4WORK-Project/lta-arch/tree/main/ARCH_planner/data).
2. Start it on the adaptation service. The path is the one inside the container:

   ```bash
   curl -X POST http://localhost:8007/api/problems -H "Content-Type: application/json" \
     -d '{"source_json_path": "/app/data/demo/planning_problem.json"}'
   ```

   The answer has a `problem_id`. Follow it at `/api/problems/<problem_id>`.

The adaptation API's `/docs` page describes how to report a change to a running mission.

## Explanations

Only plan explanations need an [Ollama](https://ollama.com) server, with the model `qwen3:8b`.
It is found at `OLLAMA_URL`, the setting the what-if tool also uses (by default, this machine).
On Kubernetes set `ltaArch.env.ARCH_OLLAMA_HOST`.

## Known limits

- amd64 only: on Apple Silicon it runs emulated and is slower.
- On Kubernetes both services run in one pod, because they share the data folder. The
  adaptation image is found by adding `-adaptation` to `ltaArch.image.repository`.

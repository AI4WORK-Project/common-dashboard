<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# LTA-SHARP planner

Transforms building and task JSON files into PRISM probabilistic models and computes
optimal human-robot task plans. Has a web dashboard and a REST API.

| | |
|---|---|
| Profile | `lta-sharp` |
| Image | `ghcr.io/ai4work-project/lta-sharp:<LTA_SHARP_TAG>` (amd64; no image published yet) |
| Address | http://localhost:8001 (`LTA_SHARP_PORT`), API docs at `/docs` |
| Through the gateway | http://lta-sharp.localhost:8088 ([gateway.md](../gateway.md)) |
| Settings | `LTA_SHARP_JAVA_MEM` (default `8g`; the 10-task demonstration needs `32g`) |
| Data | uploads kept in the `lta-sharp-uploads` volume |

## Known limits

- Needs a lot of memory; make sure Docker may use more than `LTA_SHARP_JAVA_MEM`.
- amd64 only: on Apple Silicon it runs emulated and is much slower.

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
| Image | `ghcr.io/ai4work-project/lta-sharp:<LTA_SHARP_TAG>` (amd64), the image of [its release](https://github.com/AI4WORK-Project/lta-sharp/releases); load it with `scripts/build-images.sh lta-sharp` |
| Address | http://localhost:8001 (`LTA_SHARP_PORT`), API docs at `/docs` |
| Through the gateway | http://lta-sharp.localhost:8088 ([gateway.md](../gateway.md)) |
| Settings | `LTA_SHARP_JAVA_MEM` (default `8g`, enough for about three tasks; its authors run the nine-task example with `22g` on 32 GB) |
| Data | uploads kept in the `lta-sharp-uploads` volume |

## First start

The image is a file in the release, not in a registry. Load it once, before
`docker compose up -d`:

```bash
scripts/build-images.sh lta-sharp
```

To try it, set `LTA_SHARP_JAVA_MEM=22g` (it does not finish with the default `8g`), open the dashboard and upload the two files of the
[nine-task example](https://github.com/AI4WORK-Project/lta-sharp/tree/main/examples/nine-tasks).

## Known limits

- Needs a lot of memory; make sure Docker may use more than `LTA_SHARP_JAVA_MEM`.
- amd64 only: on Apple Silicon it runs emulated and is much slower.

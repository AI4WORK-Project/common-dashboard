<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# ARCH planner

Adaptive Robot–Human Collaboration: synthesises verified task plans, adapts them after
deployment and explains them in the tone and detail a user prefers.

| | |
|---|---|
| Profile | `lta-arch` |
| Image | `ghcr.io/ai4work-project/lta-arch:<LTA_ARCH_TAG>` (no image published yet) |
| Address | http://localhost:8002 (`LTA_ARCH_PORT`); the container itself uses 8001 |
| Through the gateway | http://lta-arch.localhost:8088 ([gateway.md](../gateway.md)) |

## Known limits

- Its image build downloads EvoChecker from an outside repository; the published image
  will contain it, so nothing is downloaded at deploy time.

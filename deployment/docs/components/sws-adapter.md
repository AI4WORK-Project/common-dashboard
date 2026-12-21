<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Pilot-to-SWS adapter

Receives a scenario's own input data, converts it to the generic SWS API, calls SWS and
converts the answer back.

| | |
|---|---|
| Profile | `sws-adapter` (starts `sws` too) |
| Image | `ghcr.io/ai4work-project/pilot-to-sws-adapter:<SWS_ADAPTER_TAG>` |
| Address | http://localhost:8081 (`SWS_ADAPTER_PORT`) |
| Through the gateway | http://sws-adapter.localhost:8088 ([gateway.md](../gateway.md)) |
| Settings | `SWS_ADAPTER_PROFILE`: `logistics-real-time-adaption`, `healthcare-shift-replacement`, `education-course-adjustment` or `recommendation-review` |
| Talks to | SWS at `http://sws:8080` inside the stack |

The SWS scenario (`SWS_SCENARIO`) and the adapter profile must describe the same
scenario.

## Known limits

- The adapter's repository and image are private; see
  [images-and-access.md](../images-and-access.md).
- Since 0.1.0 the adapter refuses a request that has fields it doesn't know (HTTP 400).
  Systems that send extra fields must drop them.
- If `SWS_ADAPTER_PROFILE` is empty the adapter stops at start and says so in
  `docker compose logs sws-adapter`.

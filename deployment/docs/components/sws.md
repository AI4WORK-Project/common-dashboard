<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Sliding Work Sharing (SWS)

Decision support for dynamic work sharing between people and machines: given a work
situation, SWS suggests how much autonomy the machine gets and how much the person is
involved, with an explanation.

| | |
|---|---|
| Profile | `sws` (also started by `sws-adapter`) |
| Image | `ghcr.io/ai4work-project/sliding-work-sharing:<SWS_TAG>` (amd64) |
| Address | http://localhost:8080 (`SWS_PORT`) |
| Through the gateway | http://sws.localhost:8088 ([gateway.md](../gateway.md)) |
| Your files | `CONFIG_DIR/sws/application-<SWS_SCENARIO>.yml` and its `.fcl` rules, see [pilot-configuration.md](../pilot-configuration.md#sws-sws) |
| Source | the public sliding-work-sharing repository of the AI4WORK-Project GitHub organisation |

## Check it works

With the bundled sample (`SWS_SCENARIO=default`):

```bash
curl -s -X POST http://localhost:8080/sliding-decision -H "Content-Type: application/json" -d '{"decisionStatus":"Sliding Decision Request","slidingDecisionInputParameters":{"numberOfTrucksInQueue":7,"positionOfTruckToBePrioritized":5,"materialUrgency":30,"operationalWorkload":80}}'
```

The answer starts with `"decisionStatus":"Sliding Decision Response"`.
The API description is at http://localhost:8080/v3/api-docs.yaml.

## Known limits

- Only an amd64 image is published. On Apple Silicon it runs emulated (slower start).
- One SWS runs one scenario. For two scenarios see
  [two SWS scenarios](../pilot-configuration.md#two-sws-scenarios-on-one-machine).
- No login: keep `BIND_ADDRESS=127.0.0.1` unless it sits behind a protected proxy.

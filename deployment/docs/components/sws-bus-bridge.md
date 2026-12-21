<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Bus-to-SWS bridge

Connects Sliding Work Sharing (SWS) to the semantic bus. SWS has only a REST API, so
the bridge does the work in between. It reads each validated message from a semantic
topic and asks SWS for a decision. It then publishes the decision to a Kafka topic.

| | |
|---|---|
| Profile | `sws-bus-bridge` (starts SWS too; needs `semantic-bus` for Kafka) |
| Image | `ghcr.io/ai4work-project/sws-bus-bridge:<SWS_BUS_BRIDGE_TAG>`, published when this kit is released; Compose builds it from `components/sws-bus-bridge` when it is not there |
| Address | http://localhost:8006 (`SWS_BUS_BRIDGE_PORT`): `GET /health` |
| Through the gateway | http://sws-bus-bridge.localhost:8088 ([gateway.md](../gateway.md)) |
| Source | `components/sws-bus-bridge` in this repository |

## What goes in and out

- **In:** a message from the semantic bus (JSON-LD). For each SWS input, the bridge
  looks for a property anywhere in the message's graph.
- **To SWS:** `POST /sliding-decision` with those inputs. Yes/no values become 1/0.
- **Out:** one JSON message per input message, keyed by the message's ID:

  ```json
  {"id": "box-0017",
   "inputs": {"distanceToCentralCollectionPoint": 250.0, "fatigueLevelOfWorker": 80.0, "droneBatteryLevel": 80.0, "isDroneCurrentlyAvailable": 1.0},
   "decision": {"suggestedApproach": {"slidingDecision": "droneShouldCarryTheBox", "description": "Let the drone carry the box"},
                "shouldSupervisorBeInformed": {"slidingDecision": "yes", "description": "Inform the supervisor"}}}
  ```

`GET /health` reports `up` once the bridge reads its topic. It also gives the number of
messages decided and skipped, and whether SWS answers.

## Settings

Empty settings keep the agriculture scenario's values, shown here.

| Compose (`.env`) | Kubernetes (`swsBusBridge.env`) | Agriculture value | Meaning |
|---|---|---|---|
| `SWS_BUS_BRIDGE_INPUT_TOPIC` | `BRIDGE_INPUT_TOPIC` | `agri.box.requests.semantic` | Semantic topic to read |
| `SWS_BUS_BRIDGE_OUTPUT_TOPIC` | `BRIDGE_OUTPUT_TOPIC` | `agri.sws.decisions` | Topic for SWS's decisions |
| `SWS_BUS_BRIDGE_KEY` | `BRIDGE_KEY` | `agri:boxId` | Property that identifies a message; becomes `id` and the Kafka key |
| `SWS_BUS_BRIDGE_INPUTS` | `BRIDGE_INPUTS` | `distanceToCentralCollectionPoint=agri:distanceToCollectionPoint,fatigueLevelOfWorker=agri:fatigueLevel,droneBatteryLevel=agri:batteryLevel,isDroneCurrentlyAvailable=agri:isAvailable` | Each SWS input, `=`, the property it comes from |

Properties are written as `agri:...`, `sws:...` or `msws:...`, or as full addresses
(`https://...`). For another SWS scenario, set the topics and list that scenario's
inputs. The input names are in its `.fcl` file (`VAR_INPUT`).

## The agriculture scenario, end to end

This runs the SWS agriculture scenario from the sliding-work-sharing repository:
1. A site system sends a harvest-box transport request to `agri.box.requests`.
2. The bus validates it.
3. The bridge asks SWS who carries the box: the worker or the drone.
4. The bridge publishes the answer to `agri.sws.decisions`.

It needs the semantic bus from 1.1.0, which ships the agriculture route (off by default).

**Docker Compose**, in `.env`:

```dotenv
COMPOSE_PROFILES=semantic-bus,sws-bus-bridge
SWS_SCENARIO=agriculture
SEMBUS_ENABLE_ROUTES=agriculture-box-transport
```

and in `CONFIG_DIR/kafka-topics.txt`, the route's topics and the bridge's:

```text
agri.box.requests             1
agri.box.requests.semantic    1
agri.sws.decisions            1
```

The example `CONFIG_DIR` (`examples/default`) already has the SWS agriculture files.
With your own `CONFIG_DIR`, copy `sws/application-agriculture.yml` and
`sws/AgricultureSchedulingSlidingDecisionRules.fcl` from there.

**Kubernetes**, in your values file:

```yaml
semanticBus: {enabled: true, enableRoutes: agriculture-box-transport}
sws:
  enabled: true
  configFrom: {configMap: sws-config, mountPath: /config}   # from examples/default/sws
  args: ["--spring.config.location=file:/config/application-agriculture.yml"]
swsBusBridge: {enabled: true}
kafka:
  topics:
    - "agri.box.requests 1"
    - "agri.box.requests.semantic 1"
    - "agri.sws.decisions 1"
    # and the topics of the bus's default route: see kubernetes.md
```

**Try it** with a request in the bus's format (the format is in the semantic-message-bus
repository, `artefacts/tests/agriculture/valid-box-request.json`):

```bash
echo '{"boxId":"box-0017","harvestedAt":"2026-12-21T09:14:05Z","distanceToCollectionPointM":250,"worker":{"id":"w-03","fatigueLevel":80},"drone":{"id":"d-1","batteryLevel":80,"available":true}}' \
  | docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server kafka:9092 --topic agri.box.requests
docker compose exec kafka /opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server kafka:9092 \
  --topic agri.sws.decisions --from-beginning --max-messages 1
```

The answer is the decision above: the drone carries the box, and the supervisor is
informed. A request that breaks the bus's rules, such as a fatigue level over 100, goes
to `semantic.dead-letter` with the broken rule named, and never reaches SWS.

## Known limits

- Messages are handled one at a time, in order.
- While SWS cannot be reached, the bridge waits and retries every 5 seconds. No message
  is lost, and `/health` shows `"swsReachable": false`.
- A message without one of the inputs, or one SWS refuses (HTTP 4xx), is skipped and
  logged.
- No Kafka login: it uses the stack's own Kafka, as the other components do.

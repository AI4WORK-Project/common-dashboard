<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Logistics scheduler

A human-aware task planner. Yard management: decides which exchange point serves each truck, and when, keeping each material's stock within the exchange point's capacity.

| | |
|---|---|
| Profile | `logistics-scheduler` |
| Image | `ghcr.io/ai4work-project/logistics-scheduler:<LOGISTICS_SCHEDULER_TAG>` (public, no login needed) |
| Address | http://localhost:8003 (`LOGISTICS_SCHEDULER_PORT`); the container itself uses 5000 |
| Through the gateway | http://logistics-scheduler.localhost:8088 ([gateway.md](../gateway.md)) |
| Source and request format | [AI4WORK-Project/logistics-scheduler](https://github.com/AI4WORK-Project/logistics-scheduler) |

## Using it

- `POST /schedule`: send a problem, get the schedule back. The request format is in its
  repository's README and in the API page at `/docs`.
- `GET /last_schedule_gantt`: a web page with the last schedule: the orders scheduled at each exchange point over time.
- `GET /health`: used by the container's own health check.

## Requests through Kafka

Besides its REST API, the scheduler can take requests from a Kafka topic and send each
schedule to a reply topic. It is off by default.

**Docker Compose:** add `semantic-bus` to `COMPOSE_PROFILES` (it runs Kafka) and set
`LOGISTICS_SCHEDULER_KAFKA_TOPIC` in `.env` to the request topic. The stack's Kafka creates no
topics on its own: list the request topic and every reply topic in
`CONFIG_DIR/kafka-topics.txt` ([pilot-configuration.md](../pilot-configuration.md#semantic-bus-semantic-bus-kafka-topicstxt)).

**Kubernetes:** with `semanticBus.enabled`, set in your values file

```yaml
logisticsScheduler:
  env:
    KAFKA_BOOTSTRAP_SERVER: ai4work-kafka:9092
    KAFKA_TOPIC_LOGISTICS_INSTANCE: <request topic>
```

and add the request and reply topics to `kafka.topics`.

Each request message has the same JSON body as `POST /schedule` and the headers
`CorrelationId` and `ReplyTopic` (both required) and `TimeLimit` (seconds, optional,
default 120). The reply carries the same `CorrelationId` and a `Status` header with the
HTTP status `POST /schedule` would give.

## Known limits

- Only an amd64 image is published: on Apple Silicon it runs emulated (slower), and on
  Kubernetes it needs an amd64 node.
- Requests are solved one at a time. A long `TimeLimit` delays the requests behind it.

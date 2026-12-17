<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Semantic message bus

A Kafka Streams application: it reads messages from existing Kafka topics, maps them to
ontology-typed JSON-LD, validates them with SHACL and publishes conforming events to a
semantic topic. Non-conforming messages go to a dead-letter topic with a validation
report. The original topics and their consumers are not touched.

| | |
|---|---|
| Profile | `semantic-bus` (starts `kafka` and `kafka-topics`) |
| Image | `ghcr.io/ai4work-project/ai4work-semantic-bus-pipeline:<SEMBUS_TAG>` (no release yet) |
| Admin API | http://localhost:8082 (`SEMBUS_ADMIN_PORT`): `/healthz`, `/readyz`, `/artefacts` |
| Through the gateway | http://semantic-bus.localhost:8088 ([gateway.md](../gateway.md)) |
| Your files | `CONFIG_DIR/kafka-topics.txt`, optional `CONFIG_DIR/semantic-bus/artefacts/`, see [pilot-configuration.md](../pilot-configuration.md#semantic-bus-semantic-bus-kafka-topicstxt) |

## Connecting your site's systems to Kafka

Containers in the stack use `kafka:9092`. Your own systems connect to
`KAFKA_EXTERNAL_HOST:KAFKA_EXTERNAL_PORT` (default `localhost:9094`) with a login:

```properties
bootstrap.servers=localhost:9094
security.protocol=SASL_PLAINTEXT
sasl.mechanism=PLAIN
sasl.jaas.config=org.apache.kafka.common.security.plain.PlainLoginModule required username="ai4work" password="<KAFKA_EXTERNAL_PASSWORD>";
```

If `KAFKA_EXTERNAL_PASSWORD` is empty, this outside entrance is switched off and only
the containers of the stack can use Kafka (the Kafka log says so).

To accept connections from other machines, set `BIND_ADDRESS=0.0.0.0` and
`KAFKA_EXTERNAL_HOST` to this machine's name or IP as the other machines see it.
The connection is **not encrypted** (SASL_PLAINTEXT): do this only on a trusted network
or VPN. Kafka creates no topics by itself; list them in `kafka-topics.txt`.

## Known limits

- The bundled sample topics match the bus's public manufacturing example. Other
  scenarios need their own routes (artefacts) and topics.
- Single Kafka broker: fine for a pilot, not for high availability.

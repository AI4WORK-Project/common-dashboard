<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Context awareness

Monitors configured data sources and publishes context events to RabbitMQ.

| | |
|---|---|
| Profile | `context-awareness` (starts `rabbitmq` and `context-awareness-config`) |
| Image | `ghcr.io/ai4work-project/context-awareness/context-extraction:<CONTEXT_AWARENESS_TAG>` (no versioned image yet) |
| Through the gateway | http://context-awareness.localhost:8088 ([gateway.md](../gateway.md)) |
| Your files | `CONFIG_DIR/context-awareness/`, see [pilot-configuration.md](../pilot-configuration.md#context-awareness-context-awareness) |
| Settings | `RABBITMQ_PASSWORD`, `CONTEXT_AWARENESS_TOKEN` (access token for the monitored data source) |

At start, `context-awareness-config` fills `${RABBITMQ_USER}`, `${RABBITMQ_PASSWORD}` and
`${CONTEXT_AWARENESS_TOKEN}` into your `*.template` files, then context awareness starts
with the result. The bundled sample monitors commits of a code repository and sends
them to the `code_repo_recommendation_queue` queue.

RabbitMQ's management page is at http://localhost:15672 (`RABBITMQ_MGMT_PORT`), login
`RABBITMQ_USER` / `RABBITMQ_PASSWORD`. Your site's systems can use RabbitMQ on
`localhost:5672` (`RABBITMQ_PORT`).

## Known limits

- The first start needs internet access (the config step installs `envsubst`).
- Use letters and digits only in the password and token: they are written into XML.

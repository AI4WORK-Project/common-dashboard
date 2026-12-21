<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Your site's configuration

This repository contains **no pilot or site data**. Whoever deploys provides it.

## Where it goes

Put your files in one folder with the layout below and point `CONFIG_DIR` in `.env` at
it. The easiest place is the `config/` folder of this repository, which Git ignores:

```dotenv
CONFIG_DIR=./config
```

Any other folder on your machine works too (for example `CONFIG_DIR=/srv/ai4work-config`
or `CONFIG_DIR=C:/ai4work-config`).

```
<CONFIG_DIR>/
├── kafka-topics.txt              # semantic-bus: the Kafka topics to create
├── sws/
│   ├── application-<scenario>.yml   # one file per SWS scenario
│   └── <rules>.fcl                  # the fuzzy rules the scenario file points to
├── semantic-bus/
│   └── artefacts/                # optional: your own mappings, shapes and routes
└── context-awareness/
    ├── monitoring-config.xml.template
    ├── services-config.xml
    └── *.xsd
```

[`examples/default`](../examples/default) has this exact layout, filled with
non-confidential samples from the public component repositories. Copy it as a
starting point. You only need the folders of the components you run.

Where to get your files: ask the pilot partner or component team for your scenario's
configuration. They are kept out of this repository on purpose.

## Per component

### SWS (`sws/`)

- `application-<scenario>.yml`: the scenario configuration. Set `SWS_SCENARIO` to the
  `<scenario>` part of the file name.
- The `fclRulesFilePath` inside it must start with `/config/` (the folder as the
  container sees it), for example `fclRulesFilePath: /config/MyRules.fcl`.
- Format: see the README of the sliding-work-sharing repository, section
  "How to apply the SWS to your own application scenario".
- The example folder has two scenarios from that repository: `default` (truck
  scheduling) and `agriculture` (harvest-box transport, used with the
  [bus-to-SWS bridge](components/sws-bus-bridge.md)).

### Adapter

No files. Set `SWS_ADAPTER_PROFILE` to the scenario the adapter should translate.

### Semantic bus (`semantic-bus/`, `kafka-topics.txt`)

- `kafka-topics.txt`: one topic per line, `<topic> <partitions> [key=value ...]`.
  Lines starting with `#` are ignored. List every topic your bus routes read or write;
  the bus refuses to start if one is missing. Topics that already exist are left alone.
- `semantic-bus/artefacts/` (optional): your own mappings, SHACL shapes and routes, same
  layout as the `artefacts/` folder of the semantic-message-bus repository. Set
  `SEMBUS_ARTEFACTS_DIR=/site/artefacts` to use them.

### Context awareness (`context-awareness/`)

- `monitoring-config.xml.template`: which data sources to monitor. Write
  `${RABBITMQ_USER}`, `${RABBITMQ_PASSWORD}` and `${CONTEXT_AWARENESS_TOKEN}` where those
  values belong; they are filled in from `.env` when the stack starts, so the file itself
  holds no password.
- `services-config.xml` and the `.xsd` files: copied as they are.
- Any other file ending in `.template` is filled in the same way.

## Two SWS scenarios on one machine

One deployment runs one SWS and one adapter. For a second scenario (for example the
Education pilot's course adjustment and recommendation assessment), run a second copy
of the stack with its own settings file and project name:

```bash
cp .env course.env
cp .env recommendation.env
```

Edit each file: a different `SWS_SCENARIO`, `SWS_ADAPTER_PROFILE`, `SWS_PORT` and
`SWS_ADAPTER_PORT`. Then start each copy under its own name:

```bash
docker compose -p edu-course --env-file course.env up -d
```

```bash
docker compose -p edu-recommendation --env-file recommendation.env up -d
```

## Kubernetes

The same files go into ConfigMaps or Secrets that you create from your local folder;
see [kubernetes.md](kubernetes.md#2-your-sites-configuration).

<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Semantic bus: site artefacts (optional)

By default the bus uses the mappings, SHACL shapes and routes built into its image.

To use your own, put them in `<CONFIG_DIR>/semantic-bus/artefacts/` with the same
layout as the `artefacts/` folder of the semantic-message-bus repository, and set
`SEMBUS_ARTEFACTS_DIR=/site/artefacts` in `.env`.
List every topic your routes read or write in `<CONFIG_DIR>/kafka-topics.txt`.

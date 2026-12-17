# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
#
# The what-if backend image as its repository builds it (BASE), plus what this deployment
# needs to start it: the database schema and migrations, and the start step.
# Build context: the what_if_tool repository. Named context "ai4work": this folder.
ARG BASE
FROM ${BASE}
COPY db/ /usr/src/ai4work/db/
COPY --from=ai4work start.ts /usr/src/ai4work/start.ts

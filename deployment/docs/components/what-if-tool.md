<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# What-if tool

A web application to compare alternative scenarios (education course planning, yard
logistics, kiosk check-in logs), with optional AI assistance from a local LLM.

| | |
|---|---|
| Profile | `what-if-tool` (starts `postgres`, `what-if-api`, `what-if-ui`, `what-if-gateway`) |
| Images | `ghcr.io/ai4work-project/what-if-tool-ui` and `what-if-tool-backend`, tag `WHATIF_TAG` (no images published yet) |
| Address | http://localhost:8090 (`WHATIF_PORT`) |
| Settings | `POSTGRES_PASSWORD`, `WHATIF_JWT_SECRET`, `WHATIF_PUBLIC_URL`, `OLLAMA_URL` |

Everything is served on one address by a small gateway: `/` is the web app, `/api/` the
backend and `/ollama/` your Ollama. Only the three Ollama calls the app uses
(`generate`, `chat`, `tags`) are passed on; model management is refused.

## AI features (Ollama)

Run Ollama yourself, on this machine (the default `OLLAMA_URL`) or elsewhere, and pull
the models the tool uses. If Ollama is not reachable the tool works without AI features.

## What the images must provide

These images do not exist yet. When the what-if team publishes them, they must:

- UI: serve the built web app on port 80, reading `BACKEND_API_URL` and `OLLAMA_API_URL`
  when the container starts.
- Backend: start with `bun run start` on port `PORT` (8000) and create or update its
  database schema on start.

The what_if_tool repository today has only development images: they run the source code
mounted from disk with live reload, the UI is a Vite development server on port 5173, and
the backend has no `start` script. So [building from source](../building-images.md) is
not possible for this component until production images exist.

## Known limits

- `WHATIF_PUBLIC_URL` must be the address people actually use (for example
  `https://whatif.example.org` behind your proxy).

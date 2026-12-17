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
| Through the gateway | http://what-if.localhost:8088 ([gateway.md](../gateway.md)) |
| Settings | `POSTGRES_PASSWORD`, `WHATIF_JWT_SECRET`, `WHATIF_PUBLIC_URL`, `OLLAMA_URL` |

Everything is served on one address by a small gateway: `/` is the web app, `/api/` the
backend and `/ollama/` your Ollama. Only the three Ollama calls the app uses
(`generate`, `chat`, `tags`) are passed on; model management is refused.

## AI features (Ollama)

Run Ollama yourself, on this machine (the default `OLLAMA_URL`) or elsewhere, and pull
the models the tool uses. If Ollama is not reachable the tool works without AI features.

## How it runs

- **Images**: the what_if_tool repository's own UI and backend images. Build them with
  `scripts/build-images.sh what-if-tool` (see [building-images.md](../building-images.md)).
  The script builds the web app into static files served by nginx, and adds the
  database schema and a start step to the backend image.
- **Web app**: static files on port 80, behind the gateway. It calls `/api` and
  `/ollama/api` relative to the page, so it works under any address.
- **Backend**: on port 8000. Each start prepares the database before serving: a new
  database gets the full schema, and the tool's migrations then bring an existing one up
  to date. No sample data is loaded.
- **Uploaded images**: kept in the `what-if-uploads` volume (on Kubernetes, a 1 GiB
  volume) and served under `/uploads/`.

## Known limits

- `WHATIF_PUBLIC_URL` must be the address people actually use (for example
  `https://whatif.example.org` behind your proxy, or `http://what-if.localhost:8088`
  through the [gateway](../gateway.md)).

# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
#
# The what-if web app as static files served by nginx. Starts from the UI image the
# what_if_tool repository builds (BASE: source in /usr/src/app, dependencies installed).
# The addresses are relative, so the same image works behind any gateway address.
# Named build context "ai4work": this folder.
ARG BASE
FROM ${BASE} AS build
WORKDIR /usr/src/app
ENV VITE_BACKEND_API_URL=/api \
    VITE_OLLAMA_API_URL=/ollama/api
RUN bunx vite build

FROM nginx:1.29.3-alpine
COPY --from=ai4work ui-nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /usr/src/app/dist /usr/share/nginx/html

# SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
# SPDX-License-Identifier: MIT
# ---- SPA build ------------------------------------------------------------
FROM node:22-alpine AS shell
WORKDIR /src
COPY shell/package.json shell/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY shell/ ./
RUN npm run build

# ---- server build ----------------------------------------------------------
FROM golang:1.27-alpine AS server
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/periscope ./cmd/server

# ---- runtime ----------------------------------------------------------------
FROM alpine:3.20
RUN addgroup -g 10001 periscope && adduser -D -u 10001 -G periscope periscope && mkdir -p /data && chown periscope /data
COPY --from=server /out/periscope /app/periscope
COPY --from=shell /src/dist /app/shell-dist
COPY versions.yaml /app/versions.yaml
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/app/periscope"]
CMD ["--static", "/app/shell-dist", "--in-cluster", "--data-dir", "/data", \
     "--config", "/etc/periscope/config.yaml", \
     "--headlamp-namespace", ""]

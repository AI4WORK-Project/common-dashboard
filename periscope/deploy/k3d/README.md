<!--
SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
SPDX-License-Identifier: MIT
-->

# Local k3d setup (MVP runtime)

```bash
# create the dev cluster
k3d cluster create periscope-dev

# demo MongoDB target (StatefulSet + Service + credentials Secret)
kubectl apply -f ../demo/mongodb.yaml

# run the server against it (uses your kubeconfig — MVP decision)
cd ../../server
go run ./cmd/server --config ../config/example.yaml --addr :8080

# run the SPA
cd ../shell
npm install && npm run dev   # http://localhost:5173 (proxies /api and /plugins)
```

Log in with demo/demo (override with PERISCOPE_USER / PERISCOPE_PASSWORD).

Notes:

- The dev dialer tunnels to companion pods via API-server port-forward,
  because ClusterIPs are unreachable from the host (shortcut ledger).
- The demo `NetworkPolicy` allows open ingress for the same reason;
  tighten when the server runs in-cluster (`--in-cluster`).

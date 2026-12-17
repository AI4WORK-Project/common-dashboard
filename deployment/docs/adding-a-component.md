<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Adding a component (for maintainers)

Checklist for adding a new AI4Work component. Keep the repository free of site data
and internal addresses: `tests/guard_test.sh` fails otherwise.

1. **Image**: the component team publishes a versioned image (not only `latest`).
2. **Compose file**: `components/<profile>/compose.yaml` with
   - `profiles: [<profile>]` (and add `<profile>` to any shared service it needs, e.g.
     `infra/kafka.yaml`);
   - image tag from a `<NAME>_TAG` setting;
   - ports as `"${BIND_ADDRESS:-127.0.0.1}:${<NAME>_PORT}:<container port>"`;
   - site files mounted read-only from `${CONFIG_DIR}/<profile>`;
   - required settings checked when the container starts (not with `${VAR:?}`, which
     would force every user to set them), with a message naming the setting;
   - `restart: unless-stopped`.
3. **compose.yaml**: add the file to `include:` with `project_directory: .`.
4. **.env.example**: tag, port and secrets, in their sections, secrets empty.
5. **Sample config**: non-confidential samples in `examples/default/<profile>/`.
6. **Helm**: a `component` alias in `charts/ai4work/Chart.yaml` and its values in
   `charts/ai4work/values.yaml` (off by default); install-time checks for required
   settings in `templates/checks.yaml`.
7. **Tests**: services, rendered settings and localhost binding in
   `tests/compose_test.sh`; rendering in `tests/helm_test.sh`.
8. **Docs**: `docs/components/<profile>.md`, a README row, the settings in
   `docs/choosing-components.md`, and `docs/versions.md`.
9. **Build from source**: a `build_<profile>` function in `scripts/build-images.sh` that
   builds the same image name Compose uses, and its row in `docs/building-images.md`.
11. **Gateway** (web-facing components): a route file
    `charts/ai4work/files/gateway/routes/<name>.conf.template` in the format of
    [gateway.md](gateway.md#the-route-file) with `set $upstream http://${<NAME>_UPSTREAM};`,
    and `<NAME>_UPSTREAM` in `infra/gateway.yaml` (`service:port`) and in `gateway.upstreams`
    in `charts/ai4work/values.yaml` (full `….svc.cluster.local` name). The tests check
    that both define it.
10. **Licence**: every new file starts with the two SPDX lines (`SPDX-FileCopyrightText`
    and `SPDX-License-Identifier`). Files copied from a component keep that component's
    licence and copyright holder.

Run all checks before opening a pull request:

```bash
bash tests/guard_test.sh && bash tests/compose_test.sh && bash tests/helm_test.sh && bash tests/docs_test.sh && bash tests/build_test.sh
```

and, from the repository root, `pipx run 'reuse[charset-normalizer]' lint` (licence information on every file).

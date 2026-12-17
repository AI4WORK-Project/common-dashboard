#!/bin/sh
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Switches sign-in on or off (GATEWAY_AUTH) and keeps the routes named in GATEWAY_PUBLIC_ROUTES
# open. Runs after the templates are filled in. A wrong value stops the gateway: a typo must
# never leave components open by mistake.
set -eu
case "${GATEWAY_AUTH:-off}" in
  on|off) cp "/etc/nginx/ai4work/auth-${GATEWAY_AUTH:-off}.conf" /etc/nginx/conf.d/ai4work-auth.inc ;;
  *) echo "gateway: GATEWAY_AUTH must be on or off, not '${GATEWAY_AUTH}'" >&2; exit 1 ;;
esac
for name in $(echo "${GATEWAY_PUBLIC_ROUTES:-}" | tr ',' ' '); do
  f="/etc/nginx/conf.d/routes/$name.conf"
  [ -f "$f" ] || { echo "gateway: GATEWAY_PUBLIC_ROUTES: no built-in route $name" >&2; exit 1; }
  sed -i 's#include /etc/nginx/ai4work/proxy.conf;#include /etc/nginx/ai4work/proxy-public.conf;#' "$f"
done

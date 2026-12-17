#!/bin/sh
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Writes the gateway's landing page from the route files nginx is about to load
# (built-in and site routes). Runs after the templates are filled in.
set -eu
dir=/usr/share/nginx/ai4work
mkdir -p "$dir"
tab="$(printf '\t')"
esc() { sed 's/&/\&amp;/g; s/</\&lt;/g; s/>/\&gt;/g; s/"/\&quot;/g'; }

items="$(
  for f in /etc/nginx/conf.d/routes/*.conf /etc/nginx/conf.d/site-routes/*.conf; do
    [ -f "$f" ] || continue
    host="$(sed -n 's/^[[:space:]]*server_name[[:space:]][[:space:]]*\([^;[:space:]]*\).*/\1/p' "$f" | head -n 1)"
    [ -n "$host" ] || continue
    title="$(sed -n 's/^#[[:space:]]*title:[[:space:]]*//p' "$f" | head -n 1)"
    [ -n "$title" ] || title="${host%%.*}"
    printf '%s\t%s\n' "$title" "$host"
  done | sort -f | while IFS="$tab" read -r title host; do
    printf '    <li><a data-host="%s">%s</a></li>\n' "$(printf %s "$host" | esc)" "$(printf %s "$title" | esc)"
  done
)"

cat > "$dir/index.html" <<HTML
<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>AI4Work</title>
  <style>body{font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem;color:#222}li{margin:.4rem 0}</style>
</head>
<body>
  <h1>AI4Work components</h1>
  <p>Components that are not deployed show a "not deployed" page.</p>
  <ul>
$items
  </ul>
  <script>
    // keep the scheme and port this page was opened with (port 8088, 443 behind an Ingress, ...)
    for (const a of document.querySelectorAll("a[data-host]")) {
      a.href = location.protocol + "//" + a.dataset.host + (location.port ? ":" + location.port : "") + "/";
    }
  </script>
</body>
</html>
HTML

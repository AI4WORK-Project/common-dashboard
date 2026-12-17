#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Documentation checks: every relative link resolves, every component is documented,
# Periscope is referenced only through placeholders.
source "$(dirname "$0")/lib.sh"

# 1. relative links (and #headings) in all Markdown files resolve
bad="$(python3 - <<'PY'
import re, pathlib
bad = []
for md in pathlib.Path('.').rglob('*.md'):
    if any(p in md.parts for p in ('.git', 'charts')): continue
    for target in re.findall(r'\]\(([^)\s]+)\)', md.read_text()):
        if re.match(r'^[a-z]+:', target) or target.startswith('#') or target.startswith('<'): continue
        file, _, anchor = target.partition('#')
        path = (md.parent / file).resolve() if file else md.resolve()
        if not path.exists(): bad.append(f"{md}: {target}"); continue
        if anchor and path.suffix == '.md':
            slugs = set()
            for h in re.findall(r'^#+\s+(.*)$', path.read_text(), re.M):
                slug = re.sub(r'[^a-z0-9 _-]', '', h.strip().lower()).replace(' ', '-')
                slugs.add(slug)
            if anchor not in slugs: bad.append(f"{md}: {target} (no such heading)")
print("\n".join(bad))
PY
)"
[ -z "$bad" ] && ok "all relative links resolve" || fail "all relative links resolve" "$bad"

# 2. every profile has a page and a README row
for p in sws sws-adapter semantic-bus context-awareness lta-sharp lta-arch what-if-tool; do
  [ -f "docs/components/$p.md" ] && ok "docs/components/$p.md exists" || fail "docs/components/$p.md exists"
  grep -q "\`$p\`" README.md && ok "README lists $p" || fail "README lists $p"
done
for f in periscope dtms; do [ -f "docs/components/$f.md" ] && ok "docs/components/$f.md exists" || fail "docs/components/$f.md exists"; done

# 3. Periscope only through placeholders
for ph in '<PERISCOPE_REPO_URL>' '<PERISCOPE_CHART>' '<PERISCOPE_IMAGE>'; do
  grep -qF "$ph" docs/components/periscope.md 2>/dev/null && ok "periscope doc uses $ph" || fail "periscope doc uses $ph"
done

# 4. every variable in .env.example is explained somewhere in the docs
for v in $(grep -oE '^[A-Z_]+=' .env.example | tr -d =); do
  grep -rqF "$v" README.md docs/ 2>/dev/null || fail "docs mention $v"
done
ok "docs mention every .env variable (failures listed above)"

# 5. the required pages exist
for f in docs/choosing-components.md docs/pilot-configuration.md docs/kubernetes.md docs/images-and-access.md docs/versions.md docs/troubleshooting.md docs/upgrading.md docs/adding-a-component.md; do
  [ -f "$f" ] && ok "$f exists" || fail "$f exists"
done
grep -q "ai4work-rabbitmq" docs/kubernetes.md && ok "K8s docs name the RabbitMQ Service for context awareness" || fail "K8s docs name the RabbitMQ Service for context awareness"
grep -q 'gitlab\\.unparallel' tests/guard_test.sh && fail "guard does not spell out an internal host" || ok "guard does not spell out an internal host"
finish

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
# Periscope's code is in this repository now: no placeholders, and the docs install its chart from here
! grep -rqF '<PERISCOPE_' README.md docs && ok "no Periscope placeholders left" || fail "no Periscope placeholders left" "$(grep -rnF '<PERISCOPE_' README.md docs)"
grep -qF 'helm install periscope ../periscope/deploy/chart/periscope' docs/kubernetes.md && ok "kubernetes.md installs the chart from this repository" || fail "kubernetes.md installs the chart from this repository"
[ -f ../periscope/deploy/chart/periscope/Chart.yaml ] && ok "Periscope chart is in the repository" || fail "Periscope chart is in the repository"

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
# 4. gateway: documented, and the route template in the docs matches the real route files
grep -q '](docs/gateway.md)' README.md && ok "README links docs/gateway.md" || fail "README links docs/gateway.md"
for s in siteRoutesConfigMap site-routes svc.cluster.local 'include /etc/nginx/ai4work/proxy.conf;' ai4work_default \
         'have no login' '--dry-run=client -o yaml | kubectl -n ai4work apply -f -' 'no path' 'location /' 'proxy-body-size'; do
  grep -qF -- "$s" docs/gateway.md 2>/dev/null && ok "gateway doc mentions $s" || fail "gateway doc mentions $s"
done
same="$(python3 - <<'PY'
import re, pathlib
def norm(t):
    t = re.sub(r'# title: .*', '# title: X', t)
    t = re.sub(r'server_name [^.\s]+\.', 'server_name X.', t)
    t = re.sub(r'set \$upstream [^;]*;', 'set $upstream X;', t)
    return t.strip()
try:
    doc = pathlib.Path('docs/gateway.md').read_text()
    block = re.search(r'```nginx\n(# title:.*?)```', doc, re.S).group(1)
except Exception:
    print("no route template in docs/gateway.md"); raise SystemExit
real = pathlib.Path('charts/ai4work/files/gateway/routes/sws.conf.template').read_text()
real = real[real.index('# title:'):]
print("same" if norm(block) == norm(real) else "differs:\n" + norm(block) + "\n---\n" + norm(real))
PY
)"
[ "$same" = same ] && ok "docs route template matches the real route files" || fail "docs route template matches the real route files" "$same"

finish

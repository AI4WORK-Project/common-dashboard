# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
"""Sign-in checks against a running stack (started by auth_test.sh), as a browser and as programs.

Settings come from the environment: BASE_DOMAIN, GATEWAY_PORT, KEYCLOAK_ADMIN_PORT, KEYCLOAK_ADMIN_PASSWORD.
Standard library only. Names under BASE_DOMAIN resolve to 127.0.0.1 here, so no DNS is needed.
"""
import base64, http.cookiejar, json, os, secrets, socket, sys, urllib.error, urllib.parse, urllib.request
from html.parser import HTMLParser

D = os.environ["BASE_DOMAIN"]
PORT = os.environ["GATEWAY_PORT"]
ADMIN = f"http://localhost:{os.environ['KEYCLOAK_ADMIN_PORT']}"
HP = "" if PORT == "80" else f":{PORT}"   # port 80 (an Ingress) is left out of addresses
AUTH = f"http://auth.{D}{HP}"
APP, APP2 = f"http://app.{D}{HP}", f"http://app2.{D}{HP}"
REALM = f"{AUTH}/realms/ai4work"

_resolve = socket.getaddrinfo
def _getaddrinfo(host, *args, **kw):
    return _resolve("127.0.0.1" if host.endswith(D) else host, *args, **kw)
socket.getaddrinfo = _getaddrinfo

results = []
def check(name, cond, detail=""):
    results.append(bool(cond))
    print(("ok   - " if cond else "FAIL - ") + name + ("" if cond else f"\n       {detail}"[:600]))

class Recorder(urllib.request.HTTPRedirectHandler):
    """Follows redirects, keeping every address visited; never leaves BASE_DOMAIN or localhost."""
    def __init__(self):
        self.visited = []
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        self.visited.append(newurl)
        host = urllib.parse.urlsplit(newurl).hostname or ""
        if not (host.endswith(D) or host == "localhost"):
            raise urllib.error.HTTPError(newurl, 599, "left the deployment", headers, fp)
        return super().redirect_request(req, fp, code, msg, headers, newurl)

class NoFollow(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **kw):
        return None

def browser():
    jar, rec = http.cookiejar.CookieJar(), Recorder()
    o = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), rec)
    o.addheaders = [("Accept", "text/html,application/xhtml+xml")]
    o.recorder = rec
    return o

def call(opener, url, data=None, headers=None, method=None):
    body = urllib.parse.urlencode(data).encode() if isinstance(data, dict) else data
    r = urllib.request.Request(url, data=body, headers=headers or {}, method=method)
    try:
        with opener.open(r, timeout=60) as resp:
            return resp.status, resp.geturl(), resp.read().decode("utf-8", "replace"), resp.headers
    except urllib.error.HTTPError as e:
        return e.code, e.geturl() if hasattr(e, "geturl") else url, e.read().decode("utf-8", "replace") if e.fp else "", e.headers

class FirstForm(HTMLParser):
    """The page's first form: where it posts, and its hidden fields."""
    def __init__(self):
        super().__init__(); self.action = None; self.fields = {}; self.done = False
    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "form" and self.action is None:
            self.action = a.get("action")
        elif tag == "input" and self.action is not None and not self.done and a.get("type") == "hidden":
            self.fields[a.get("name")] = a.get("value") or ""
    def handle_endtag(self, tag):
        if tag == "form":
            self.done = True

def submit(opener, page_url, page_html, **values):
    f = FirstForm(); f.feed(page_html)
    assert f.action, "no form on the page"
    return call(opener, urllib.parse.urljoin(page_url, f.action.replace("&amp;", "&")), {**f.fields, **values})

def sign_in(opener, page_url, page_html, user, password):
    return submit(opener, page_url, page_html, username=user, password=password)

plain = urllib.request.build_opener(NoFollow())

# --- Set up through the admin console's port (this machine only): a person, a group, two programs
st, _, body, _ = call(plain, f"{ADMIN}/realms/master/protocol/openid-connect/token",
                      {"grant_type": "password", "client_id": "admin-cli", "username": "admin",
                       "password": os.environ["KEYCLOAK_ADMIN_PASSWORD"]})
check("admin console's port gives an admin token", st == 200, f"{st} {body[:200]}")
H = {"Authorization": "Bearer " + json.loads(body)["access_token"], "Content-Type": "application/json"}
def admin(path, obj=None, method="POST"):
    return call(plain, f"{ADMIN}/admin/realms/ai4work{path}", json.dumps(obj).encode() if obj is not None else None, H, method)

pw = secrets.token_hex(12)
admin("/groups", {"name": "team-a"})
admin("/users", {"username": "tester", "enabled": True, "email": "tester@example.org", "emailVerified": True,
                 "firstName": "Test", "lastName": "User",
                 "credentials": [{"type": "password", "value": pw, "temporary": False}]})
admin("/users", {"username": "newcomer", "enabled": True, "email": "newcomer@example.org", "emailVerified": True,
                 "firstName": "New", "lastName": "Comer",
                 "credentials": [{"type": "password", "value": pw, "temporary": True}]})
uid = json.loads(admin("/users?username=tester&exact=true", method="GET")[2])[0]["id"]
gid = json.loads(admin("/groups?search=team-a", method="GET")[2])[0]["id"]
admin(f"/users/{uid}/groups/{gid}", method="PUT")
audience = {"name": "gateway audience", "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
            "config": {"included.client.audience": "ai4work-gateway", "access.token.claim": "true"}}
machine = {"enabled": True, "publicClient": False, "serviceAccountsEnabled": True, "standardFlowEnabled": False}
admin("/clients", {**machine, "clientId": "test-machine", "secret": pw, "protocolMappers": [audience]})
admin("/clients", {**machine, "clientId": "other-machine", "secret": pw})

# --- A person in a browser
b = browser()
st, url, page, _ = call(b, f"{APP}/whoami")
check("browser: a component sends you to Keycloak's sign-in page",
      st == 200 and url.startswith(f"{REALM}/protocol/openid-connect/auth") and "<form" in page, f"{st} {url}")
st, url, page, _ = sign_in(b, url, page, "tester", pw)
check("browser: after signing in you are back at the component, which knows you",
      st == 200 and url == f"{APP}/whoami" and page.startswith("user=[tester] email=[] groups=[/team-a,"), f"{st} {url} {page[:200]}")
st, url, page, _ = call(b, f"{APP2}/")
check("browser: another component opens without signing in again",
      st == 200 and url == f"{APP2}/" and page.startswith("user=[tester]"), f"{st} {url} {page[:200]}")
st, _, _, _ = call(b, f"{AUTH}/admin/")
check("browser: Keycloak's admin console is not reachable through the gateway", st == 404, st)

b.recorder.visited.clear()
st, url, page, _ = call(b, f"{APP}/oauth2/start?rd=http://evil.example/")
hosts = {urllib.parse.urlsplit(u).hostname for u in b.recorder.visited}
check("browser: no redirect outside BASE_DOMAIN after sign-in", "evil.example" not in hosts and st != 599,
      f"{st} {b.recorder.visited}")

# The sign-out link docs/gateway-sign-in.md gives: ends the gateway's session, then Keycloak's.
keycloak_logout = f"{REALM}/protocol/openid-connect/logout?client_id=ai4work-gateway"
st, url, page, _ = call(b, f"{APP}/oauth2/sign_out?rd=" + urllib.parse.quote(keycloak_logout, safe=""))
st, url, page, _ = submit(b, url, page)   # Keycloak asks to confirm
st, url, page, _ = call(b, f"{APP}/whoami")
check("browser: after signing out, you must sign in again",
      st == 200 and url.startswith(f"{REALM}/protocol/openid-connect/auth") and 'name="password"' in page, f"{st} {url} {page[:200]}")

n = browser()
st, url, page, _ = call(n, f"{APP}/whoami")
st, url, page, _ = sign_in(n, url, page, "newcomer", pw)
check("browser: a new user with a temporary password must choose a new one", "password-new" in page, f"{st} {url}")

# --- Programs with tokens
def token(client):
    st, _, body, _ = call(plain, f"{REALM}/protocol/openid-connect/token",
                          {"grant_type": "client_credentials", "client_id": client, "client_secret": pw})
    return json.loads(body)["access_token"] if st == 200 else f"<{st} {body[:120]}>"
api = {"Accept": "application/json"}
st, _, body, _ = call(plain, f"{APP}/whoami", headers=api)
check("program: no token gets 401", st == 401, f"{st} {body[:200]}")
t = token("test-machine")
st, _, body, _ = call(plain, f"{APP}/whoami", headers={**api, "Authorization": f"Bearer {t}"})
check("program: a token for the gateway gets through, and the component knows the program",
      st == 200 and body.startswith("user=[service-account-test-machine]"), f"{st} {body[:200]}")
try:
    claims = json.loads(base64.urlsafe_b64decode(t.split(".")[1] + "=="))
    life = claims["exp"] - claims["iat"]
except Exception as e:
    life = f"<{e}>"
check("program: a token lasts one hour", life == 3600, f"lifetime {life}")
st, _, body, _ = call(plain, f"{APP}/whoami", headers={**api, "Authorization": f"Bearer {token('other-machine')}"})
check("program: a token for another client is refused", st == 401, f"{st} {body[:200]}")
head, payload, sig = t.split(".")
bad = ".".join([head, payload, ("A" if sig[0] != "A" else "B") + sig[1:]])
st, _, body, _ = call(plain, f"{APP}/whoami", headers={**api, "Authorization": f"Bearer {bad}"})
check("program: a tampered token is refused", st == 401, f"{st} {body[:200]}")

# --- The admin console itself works on its own port
st, url, page, _ = call(urllib.request.build_opener(), f"{ADMIN}/admin/")
check("admin console opens on this machine's admin port", st == 200 and url.startswith(ADMIN + "/admin/"), f"{st} {url}")

print(f"# {sum(results)} passed, {len(results) - sum(results)} failed")
sys.exit(0 if all(results) else 1)

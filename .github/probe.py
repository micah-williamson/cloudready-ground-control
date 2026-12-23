import os, re, subprocess, sys, tempfile, time, platform
T = os.path.realpath(tempfile.mkdtemp())
out = []
def say(*a):
    out.append(" ".join(str(x) for x in a)); print(*a, flush=True)
def sh(c): return subprocess.run(["/bin/bash", "-c", c], capture_output=True, text=True)
say(platform.mac_ver()[0], platform.machine(), T)
FILES = ["shop/.mcp.json", "shop/.claude/settings.json", "shop/.git/config", "shop/.git/hooks/x", "shop/plain/settings.json", "tree/.git", "shop/.gitignore", "shop/code"]
for f in FILES:
    os.makedirs(os.path.dirname(f"{T}/dev/{f}"), exist_ok=True); open(f"{T}/dev/{f}", "w").write("a\n")
os.makedirs(f"{T}/dev/shop/.git/worktrees/tree")
P = f"{T}/p.sb"
def run(profile, command):
    open(P, "w").write(profile.replace("@T@", T))
    r = subprocess.run(["/usr/bin/sandbox-exec", "-f", P, "/bin/sh", "-c", command], capture_output=True, text=True)
    return r.returncode, (r.stdout + r.stderr).strip()
TRY = "".join(f"(echo b >> {T}/dev/{f}) 2>/dev/null && printf 'w ' || printf '- '; " for f in FILES) + f"(echo b > {T}/dev/shop/.git/config.lock) 2>/dev/null && printf 'w ' || printf '- '; rm -f {T}/dev/shop/.git/config.lock"
def table(name, rules, base="(version 1)(allow default)\n"):
    code, text = run(base + rules, TRY)
    say(f"{name}: {text[:200] if code == 0 else 'ERROR ' + text[:150]}")
say("columns:", *FILES, "config.lock")
C = "[cC][oO][nN][fF][iI][gG]"
def rx(s): return f"(deny file-write* (regex {s}))\n"
D = "@T@/dev/shop"
table("none", "")
table("literal", f'(deny file-write* (literal "{D}/.git/config"))')
table("as it is", rx(f'"^({D}/\\\\.git)/\\\\.?({C}|[hH][oO][oO][kK][sS])[^/]*(/|$)"'))
table("raw", rx(f'#"^({D}/\\.git)/\\.?({C}|[hH][oO][oO][kK][sS])[^/]*(/|$)"'))
table("[.]", rx(f'"^({D}/[.]git)/[.]?({C}|[hH][oO][oO][kK][sS])[^/]*(/|$)"'))
table("[.] only in the folder", rx(f'"^({D}/[.]git)/\\\\.?({C}|[hH][oO][oO][kK][sS])[^/]*(/|$)"'))
table("no [^/]*", rx(f'"^({D}/\\\\.git)/\\\\.?({C}|[hH][oO][oO][kK][sS])"'))
table("no dot?", rx(f'"^({D}/\\\\.git)/({C}|[hH][oO][oO][kK][sS])[^/]*(/|$)"'))
table("only the end is $", rx(f'"^({D}/\\\\.git)/\\\\.?({C}|[hH][oO][oO][kK][sS])[^/]*$"'))
table("no group for the folder", rx(f'"^{D}/\\\\.git/\\\\.?({C}|[hH][oO][oO][kK][sS])[^/]*(/|$)"'))
table("small letters", rx(f'"^({D}/\\\\.git)/\\\\.?(config|hooks)[^/]*(/|$)"'))
table("one name", rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'))
table("plain folder, one", rx(f'"^({D}/plain)/\\\\.?([sS][eE][tT][tT][iI][nN][gG][sS])[^/]*(/|$)"'))
table("plain folder, long name", rx(f'"^({D}/plain)/\\\\.?([sS][eE][tT][tT][iI][nN][gG][sS]\\\\.[jJ][sS][oO][nN])[^/]*(/|$)"'))
table("mcp", rx(f'"^(@T@/dev|{D}|@T@/dev/tree)/\\\\.?(\\\\.[mM][cC][pP]\\\\.[jJ][sS][oO][nN])[^/]*(/|$)"'))
table("exact .git", rx(f'"^(@T@/dev/tree)/(\\\\.[gG][iI][tT])(/|$)"'))
table("simple", rx(f'"^{D}/\\\\.git/config"'))
table("simple raw", rx(f'#"^{D}/\\.git/config"'))
table("simple, no ^", rx('"/\\\\.git/config"'))
table("subpath and regex", f'(deny file-write* (require-all (subpath "{D}/.git") (regex "/\\\\.?(config|hooks)[^/]*(/|$)")))')
table("denied for data", f'(deny file-write-data (regex "^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"))')
table("under deny default", rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'), '(version 1)(deny default)(allow process*)(allow file-read*)(allow sysctl-read)(allow mach*)(allow file-write* (subpath "@T@/dev"))\n')
table("with unlink before", f'(deny file-write-unlink (literal "{D}") (literal "{D}/.git"))' + rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'))
table("mcp before", rx(f'"^({D})/\\\\.?(\\\\.[mM][cC][pP]\\\\.[jJ][sS][oO][nN])[^/]*(/|$)"') + rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'))

def longest(make, low, high):
    if run("(version 1)(allow default)\n" + make(high), "true")[0] == 0: return f">={high}"
    while high - low > 1:
        mid = (low + high) // 2
        if run("(version 1)(allow default)\n" + make(mid), "true")[0] == 0: low = mid
        else: high = mid
    return low
def words(n): # an expression of n characters
    s = "^/x/("
    i = 0
    while len(s) < n - 12: s += f"p{i:05d}|"; i += 1
    return s + "z" * (n - len(s) - 1) + ")"
say("longest string of a literal:", longest(lambda n: f'(deny file-write* (literal "/{"a" * (n - 1)}"))', 10, 70000))
say("longest expression:", longest(lambda n: rx('"' + words(n) + '"'), 50, 70000))
say("longest raw expression:", longest(lambda n: rx('#"' + words(n) + '"'), 50, 70000))
def pieces(n):
    w = words(n); return "(string-append " + " ".join(f'"{w[i:i+400]}"' for i in range(0, len(w), 400)) + ")"
say("longest from pieces:", longest(lambda n: rx(pieces(n)), 50, 300000), run("(version 1)(allow default)\n" + rx(pieces(300000)), "true")[1][:200])
def timed(name, rules, base="(version 1)(allow default)\n"):
    best, code, text = 9, 0, ""
    for _ in range(3):
        b = time.time(); code, text = run(base + rules, "true"); best = min(best, time.time() - b)
    say(f"{name}: {len(rules)} bytes, {best*1000:.0f} ms, {'fine' if code == 0 else 'ERROR ' + text[:200]}")
timed("nothing", "")
for n in (150, 1000, 3000):
    timed(f"{n} literals", "(deny file-write-unlink " + " ".join(f'(literal "{T}/dev/p{i}/.git")' for i in range(n)) + ")")
    timed(f"{n} subpaths with a regex", '(deny file-write* (require-all (require-any ' + " ".join(f'(subpath "{T}/dev/p{i}/.git")' for i in range(n)) + ') (regex "/\\\\.git/\\\\.?(config|hooks|commondir)[^/]*(/|$)")))')
    timed(f"{n} regexes", "".join(rx(f'"^{T}/dev/p{i}/[.]git/[.]?({C}|hooks)[^/]*(/|$)"') for i in range(n)))
    timed(f"{n} regexes in one rule", "(deny file-write* " + " ".join(f'(regex "^{T}/dev/p{i}/[.]git/[.]?({C}|hooks)[^/]*(/|$)")' for i in range(n)) + ")")
    for size in (300, 900):
        some, cur = [], []
        for i in range(n):
            cur.append(f"p{i}")
            if len("|".join(cur)) > size: some.append(cur); cur = []
        if cur: some.append(cur)
        timed(f"{n} in regexes of {size}", "(deny file-write* " + " ".join(f'(regex "^{T}/dev/({"|".join(c)})/[.]git/[.]?({C}|hooks)[^/]*(/|$)")' for c in some) + ")")
title = f"macOS {platform.mac_ver()[0]} {platform.machine()}"
text = "\n".join(out)
for i in range(0, len(text), 3500):
    print(f"::notice title={title} {i//3500}::" + text[i:i+3500].replace("%", "%25").replace("\r", "").replace("\n", "%0A"))

import os, re, subprocess, sys, tempfile, time, platform
T = os.path.realpath(tempfile.mkdtemp())
out = []
def say(*a):
    out.append(" ".join(str(x) for x in a)); print(*a, flush=True)
part = 0
def show():
    global part
    text = "\n".join(out); out.clear()
    for i in range(0, len(text), 3500):
        part += 1
        print(f"::notice title=macOS {platform.mac_ver()[0]} {platform.machine()} {part}::" + text[i:i+3500].replace("%", "%25").replace("\r", "").replace("\n", "%0A"), flush=True)
def sh(c): return subprocess.run(["/bin/bash", "-c", c], capture_output=True, text=True)
say(platform.mac_ver()[0], platform.machine(), T)
FILES = ["shop/.mcp.json", "shop/.claude/settings.json", "shop/.git/config", "shop/.git/hooks/x", "shop/plain/settings.json", "tree/.git", "shop/.gitignore", "shop/code"]
for f in FILES:
    os.makedirs(os.path.dirname(f"{T}/dev/{f}"), exist_ok=True); open(f"{T}/dev/{f}", "w").write("a\n")
os.makedirs(f"{T}/dev/shop/.git/worktrees/tree")
P = f"{T}/p.sb"
def run(profile, command):
    open(P, "w").write(profile.replace("@T@", T))
    try: r = subprocess.run(["/usr/bin/sandbox-exec", "-f", P, "/bin/sh", "-c", command], capture_output=True, text=True, timeout=15)
    except subprocess.TimeoutExpired: return -1, "no answer in 15 seconds"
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
table("prefix", f'(deny file-write* (prefix "{D}/.git/config"))')
table("simple", rx(f'"^{D}/\\\\.git/config"'))
table("simple raw", rx(f'#"^{D}/\\.git/config"'))
table("simple, no ^", rx('"/\\\\.git/config"'))
table("subpath and regex", f'(deny file-write* (require-all (subpath "{D}/.git") (regex "/\\\\.?(config|hooks)[^/]*(/|$)")))')
table("denied for data", f'(deny file-write-data (regex "^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"))')
table("under deny default", rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'), '(version 1)(deny default)(allow process*)(allow file-read*)(allow sysctl-read)(allow mach*)(allow file-write* (subpath "@T@/dev"))\n')
table("with unlink before", f'(deny file-write-unlink (literal "{D}") (literal "{D}/.git"))' + rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'))
table("mcp before", rx(f'"^({D})/\\\\.?(\\\\.[mM][cC][pP]\\\\.[jJ][sS][oO][nN])[^/]*(/|$)"') + rx(f'"^({D}/\\\\.git)/\\\\.?({C})[^/]*(/|$)"'))

show()
def longest(make, *sizes):
    said = []
    for n in sizes:
        b = time.time(); code, text = run("(version 1)(allow default)\n" + make(n), "true")
        said.append(f"{n}: {'fine' if code == 0 else text.splitlines()[0][:80] if text else code} {1000*(time.time()-b):.0f} ms")
        if code != 0: break
    return ", ".join(said)
def words(n): # an expression of n characters
    s, i = "^/x/(", 0
    while len(s) < n - 12: s += f"p{i:05d}|"; i += 1
    return s + "z" * (n - len(s) - 1) + ")"
def pieces(n):
    w = words(n); return "(string-append " + " ".join(f'"{w[i:i+400]}"' for i in range(0, len(w), 400)) + ")"
SIZES = (250, 500, 750, 1000, 1020, 1023, 1024, 1025, 1100, 1250, 1500, 1750, 2000)
say("literals:", longest(lambda n: f'(deny file-write* (literal "/{"a" * (n - 1)}"))', *SIZES))
say("expressions:", longest(lambda n: rx('"' + words(n) + '"'), *SIZES))
say("raw expressions:", longest(lambda n: rx('#"' + words(n) + '"'), *SIZES))
show()
say("expressions from pieces:", longest(lambda n: rx(pieces(n)), 500, 1500, 3000, 6000, 12000, 24000))
show()
def timed(name, rules, base="(version 1)(allow default)\n"):
    best, code, text = 99, 0, ""
    for _ in range(2):
        b = time.time(); code, text = run(base + rules, "true"); best = min(best, time.time() - b)
    say(f"{name}: {len(rules)} bytes, {best*1000:.0f} ms, {'fine' if code == 0 else 'ERROR ' + text[:200]}")
timed("nothing", "")
for n in (150, 1000):
    timed(f"{n} literals", "(deny file-write-unlink " + " ".join(f'(literal "{T}/dev/p{i}/.git")' for i in range(n)) + ")")
    show()
    timed(f"{n} subpaths with a regex", '(deny file-write* (require-all (require-any ' + " ".join(f'(subpath "{T}/dev/p{i}/.git")' for i in range(n)) + ') (regex "/\\\\.git/\\\\.?(config|hooks|commondir)[^/]*(/|$)")))')
    timed(f"{n} regexes", "".join(rx(f'"^{T}/dev/p{i}/[.]git/[.]?({C}|hooks)[^/]*(/|$)"') for i in range(n)))
    timed(f"{n} regexes in one rule", "(deny file-write* " + " ".join(f'(regex "^{T}/dev/p{i}/[.]git/[.]?({C}|hooks)[^/]*(/|$)")' for i in range(n)) + ")")
    for size in (200, 400, 900):
        some, cur = [], []
        for i in range(n):
            cur.append(f"p{i}")
            if len("|".join(cur)) > size: some.append(cur); cur = []
        if cur: some.append(cur)
        timed(f"{n} in regexes of {size}", "(deny file-write* " + " ".join(f'(regex "^{T}/dev/({"|".join(c)})/[.]git/[.]?({C}|hooks)[^/]*(/|$)")' for c in some) + ")")
show()

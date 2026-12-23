import json, os, platform, shutil, subprocess, sys, time
if len(sys.argv) > 1: # in the sandbox: what of this works?
    got = []
    for kind, p in json.load(open(sys.argv[1])):
        try:
            if kind == "open": os.close(os.open(p, os.O_WRONLY))
            elif kind == "make": os.close(os.open(p, os.O_WRONLY | os.O_CREAT | os.O_EXCL)); os.unlink(p)
            elif kind == "mkdir": os.mkdir(p); os.rmdir(p)
            elif kind == "move": os.rename(p, p + "~"); os.rename(p + "~", p)
            elif kind == "time":
                b = time.time()
                for i in range(2000): os.close(os.open(f"{p}/f{i}", os.O_WRONLY | os.O_CREAT)); os.unlink(f"{p}/f{i}")
                got.append(round((time.time() - b) * 1e6 / 4000, 1)); continue
            got.append(1)
        except PermissionError: got.append(0)
        except OSError as e: got.append(str(e))
    print(json.dumps(got)); sys.exit()
out, part = [], 0
def say(*a):
    out.append(" ".join(str(x) for x in a)[:1500]); print(*a, flush=True)
def show():
    global part
    if not out: return
    text = "\n".join(out); out.clear()
    for i in range(0, len(text), 3500):
        part += 1
        print(f"::notice title=macOS {platform.mac_ver()[0]} {platform.machine()} {part}::" + text[i:i+3500].replace("%", "%25").replace("\r", "").replace("\n", "%0A"), flush=True)
FAKE = platform.system() != "Darwin"
def run(rules, tries):
    open("/tmp/p.sb", "w").write("(version 1)(allow default)\n" + rules); json.dump(tries, open("/tmp/tries", "w"))
    b = time.time()
    try: r = subprocess.run(([] if FAKE else ["/usr/bin/sandbox-exec", "-f", "/tmp/p.sb"]) + [sys.executable, os.path.abspath(__file__), "/tmp/tries"], capture_output=True, text=True, timeout=60)
    except subprocess.TimeoutExpired: return None, "no answer"
    return (json.loads(r.stdout), time.time() - b) if r.returncode == 0 else (None, r.stderr[:300])
def compiled(rules):
    open("/tmp/p.sb", "w").write("(version 1)(allow default)\n" + rules); best = 99
    for _ in range(3):
        b = time.time(); r = subprocess.run(([] if FAKE else ["/usr/bin/sandbox-exec", "-f", "/tmp/p.sb"]) + ["/usr/bin/true"], capture_output=True, text=True); best = min(best, time.time() - b)
    return f"{len(rules)} bytes, {best*1000:.0f} ms" + ("" if r.returncode == 0 else " ERROR " + r.stderr[:100])
def ranges(l):
    s = []
    for x in l:
        if s and s[-1][1] == x - 1: s[-1][1] = x
        else: s.append([x, x])
    return ",".join(str(a) if a == b else f"{a}-{b}" for a, b in s) or "none"
def project(p):
    os.makedirs(p + "/.git/hooks"); os.makedirs(p + "/.git/objects"); os.makedirs(p + "/.claude")
    for f in ("/.git/config", "/.git/HEAD", "/.git/hooks/x", "/.mcp.json", "/.claude/settings.json"): open(p + f, "w").write("a")
ROOT = "/private/tmp/q" if not FAKE else "/tmp/q"
shutil.rmtree(ROOT, ignore_errors=True)
SHUT = [("open", "/.git/config"), ("open", "/.git/hooks/x"), ("make", "/.git/config.lock"), ("make", "/.git/CONFIG.Lock"), ("make", "/.git/commondir"), ("make", "/.git/hooks/new"), ("mkdir", "/.git/hooks/d")]
DOT = [("make", "/.git/.config.swp")]
FREE = [("open", "/.git/HEAD"), ("make", "/.git/objects/config"), ("make", "/.git/myconfig"), ("make", "/code"), ("make", "/.gitignore")]
C, H, M = "[cC][oO][nN][fF][iI][gG]", "[hH][oO][oO][kK][sS]", "[cC][oO][mM][mM][oO][nN][dD][iI][rR]"
q = lambda s: '"' + s.replace("\\", "\\\\") + '"'
def deny(what, expressions): return f"(deny {what} " + "\n".join(f"(regex {q(e)})" for e in expressions) + ")\n"

# 1. Does it depend on the length of the path?
LENGTHS = list(range(1, 181))
for L in LENGTHS: project(f"{ROOT}/{'a'*L}")
FORMS = {
    "as it is": r"^(@)/\.?(C|H|M)[^/]*(/|$)", "no group": r"^@/\.?(C|H|M)[^/]*(/|$)", "no end": r"^(@)/\.?(C|H|M)", "no group, no end": r"^@/\.?(C|H|M)",
    "no group, no dot, no end": r"^@/(C|H|M)", "no dot": r"^(@)/(C|H|M)[^/]*(/|$)", "[.]": r"^@/[.]?(C|H|M)[^/]*(/|$)", "[.], no end": r"^@/[.]?(C|H|M)", "two": r"^@/([.](C|H|M)|C|H|M)", "small": r"^(@)/\.?(config|hooks|commondir)[^/]*(/|$)",
    "small, no end": r"^@/(config|hooks|commondir)", "end only": r"^@/(C|H|M)(/|$)", "end only small": r"^@/(config|hooks|commondir)(/|$)"}
for at, (name, form) in enumerate(FORMS.items()):
    if at % 4 == 0: show()
    form = form.replace("C", C).replace("H", H).replace("M", M)
    for dot in (r"\.", "[.]"):
        rules = deny("file-write*", [form.replace("@", f"{ROOT}/{'a'*L}/{dot}git") for L in LENGTHS])
        tries = [(k, f"{ROOT}/{'a'*L}{p}") for L in LENGTHS for k, p in SHUT + DOT + FREE]
        got, info = run(rules, tries)
        if got is None: say(f"{name} {dot}: {info}"); continue
        n = len(SHUT + DOT + FREE); bad = []
        for i, (k, p) in enumerate(SHUT + DOT + FREE):
            want = 0 if i < len(SHUT + DOT) else 1
            wrong = [L for j, L in enumerate(LENGTHS) if got[j*n+i] != want]
            if wrong: bad.append(f"{p}: {ranges(wrong)}")
        say(f"{name} {dot}: " + ("ALL RIGHT" if not bad else "wrong for lengths " + "; ".join(bad)))
show()
say(f"(the path before the {'a'} is {len(ROOT) + 1} long)")
for name, form in {"frozen": r"^@(/D(git|claude))?$", "frozen, 3": r"^(@|@/Dgit|@/Dclaude)$", "one name": r"^@/D[gG][iI][tT](/|$)", "one name, grouped": r"^@/(D[gG][iI][tT])(/|$)"}.items():
    for dot in (r"\.", "[.]"):
        exact = "one" in name
        rules = deny("file-write*" if exact else "file-write-unlink", [form.replace("@", f"{ROOT}/{'a'*L}").replace("D", dot) for L in LENGTHS])
        what = [("open", "/.git/HEAD", 0), ("make", "/.git/new", 0), ("make", "/.gitignore", 1), ("make", "/code", 1)] if exact else [("move", "", 0), ("move", "/.git", 0), ("move", "/.claude", 0), ("move", "/.git/hooks", 1), ("make", "/x", 1)]
        got, info = run(rules, [(k, f"{ROOT}/{'a'*L}{p}") for L in LENGTHS for k, p, _ in what])
        if got is None: say(f"{name} {dot}: {info}"); continue
        bad = [f"{k} {p}: {ranges(w)}" for i, (k, p, want) in enumerate(what) if (w := [L for j, L in enumerate(LENGTHS) if got[j*len(what)+i] != want])]
        say(f"{name} {dot}: " + ("ALL RIGHT" if not bad else "wrong for lengths " + "; ".join(bad)))
show()
shutil.rmtree(ROOT)

# 2. Many projects, several in one expression
N = 1000
names = [f"project-{i}" for i in range(N)]
for p in names: project(f"{ROOT}/{p}")
for size in (100, 200, 400, 800):
    some, cur = [], []
    for p in names:
        cur.append(p)
        if len("|".join(cur)) > size: some.append(cur); cur = []
    if cur: some.append(cur)
    for name, form in {"names": rf"^{ROOT}/(@)/[.]git/({C}|{H}|{M})", "names, dot": rf"^{ROOT}/(@)/[.]git/[.]?({C}|{H}|{M})"}.items():
        rules = deny("file-write*", [form.replace("@", "|".join(c)) for c in some]) + deny("file-write-unlink", [rf"^{ROOT}/({'|'.join(c)})(/[.]git|/[.]claude)?$" for c in some])
        what = [(k, p, 0) for k, p in SHUT] + [(k, p, 1) for k, p in FREE] + [("move", "", 0), ("move", "/.git", 0), ("move", "/.claude", 0)]
        got, info = run(rules, [(k, f"{ROOT}/{n}{p}") for n in names for k, p, _ in what] + [("time", ROOT)])
        if got is None: say(f"{size} {name}: {info}"); continue
        bad = [f"{k} {p}: {ranges(w)}" for i, (k, p, want) in enumerate(what) if (w := [j for j in range(N) if got[j*len(what)+i] != want])]
        say(f"{size} {name}: {len(some)*2} expressions, {compiled(rules)}, {got[-1]} us for a file, " + ("ALL RIGHT" if not bad else "wrong for " + "; ".join(bad)))
say("without rules:", compiled(""), run("", [("time", ROOT)])[0], "us for a file")
show()

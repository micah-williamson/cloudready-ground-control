import ctypes, json, os, platform, random, shutil, subprocess, sys, time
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
class Profile(ctypes.Structure): _fields_ = [("kind", ctypes.c_void_p), ("data", ctypes.c_void_p), ("size", ctypes.c_size_t)]
lib = None
if platform.system() == "Darwin":
    lib = ctypes.CDLL("/usr/lib/libsandbox.1.dylib")
    lib.sandbox_compile_string.restype = ctypes.POINTER(Profile)
    lib.sandbox_compile_string.argtypes = [ctypes.c_char_p, ctypes.c_void_p, ctypes.POINTER(ctypes.c_char_p)]
def compiled(name, *rules):
    text = "(version 1)(allow default)\n" + "".join(rules)
    if not lib: return say(f"{name}: {len(text)} text")
    err = ctypes.c_char_p(); b = time.time()
    p = lib.sandbox_compile_string(text.encode(), None, ctypes.byref(err)); took = (time.time() - b) * 1000
    say(f"{name}: text {len(text)}, " + (f"compiled {p.contents.size}" if p else "ERROR " + (err.value or b"").decode()[:150]) + f", {took:.0f} ms")
q = lambda s: '"' + s.replace("\\", "\\\\") + '"'
def deny(what, expressions): return f"(deny {what} " + "\n".join(f"(regex {q(e)})" for e in expressions) + ")\n"
def both(what, a, b): return "".join(f"(deny {what} (require-all (regex {q(x)}) (regex {q(b)})))\n" for x in a)
def any_(what, a, b): return f"(deny {what} (require-all (require-any " + " ".join(f"(regex {q(x)})" for x in a) + f") (regex {q(b)})))\n"
def c(s): return "".join(f"[{x}{x.upper()}]" if x.isalpha() else "[.]" if x == "." else x for x in s)
def chunks(l, size=300):
    some, cur = [], []
    for p in l:
        cur.append(p)
        if len("|".join(cur)) > size: some.append(cur); cur = []
    return some + ([cur] if cur else [])
FAKE = platform.system() != "Darwin"
def run(rules, tries):
    open("/tmp/p.sb", "w").write("(version 1)(allow default)\n" + rules); json.dump(tries, open("/tmp/tries", "w"))
    b = time.time()
    try: r = subprocess.run(([] if FAKE else ["/usr/bin/sandbox-exec", "-f", "/tmp/p.sb"]) + [sys.executable, os.path.abspath(__file__), "/tmp/tries"], capture_output=True, text=True, timeout=60)
    except subprocess.TimeoutExpired: return None, "no answer"
    return (json.loads(r.stdout), time.time() - b) if r.returncode == 0 else (None, r.stderr[:300])
def ranges(l):
    s = []
    for x in l:
        if s and s[-1][1] == x - 1: s[-1][1] = x
        else: s.append([x, x])
    return ",".join(str(a) if a == b else f"{a}-{b}" for a, b in s) or "none"

ROOT = "/private/tmp/somebody/dev" if not FAKE else "/tmp/somebody/dev"
random.seed(1); W = "shop api web site admin billing mail docs tools infra mobile auth search data cloud proxy worker report import export".split()
def ex(l, end, size=300): return [f"^{ROOT}/({'|'.join(x)}){end}" for x in chunks([p.replace('.', '[.]') for p in l], size)]
GIT = "/(" + "|".join(map(c, ("config", "hooks", "commondir"))) + "|[.](" + "|".join(map(c, ("config", "hooks", "commondir"))) + "))"
TREE = "/(" + "|".join(map(c, ("commondir", "gitdir", "config.worktree"))) + ")"
FORMS = {
    "together": lambda x: f"(regex {q(x)})",
    "subpath first": lambda x: f'(require-all (subpath "{ROOT}") (regex {q(x)}))',
    "subpath last": lambda x: f'(require-all (regex {q(x)}) (subpath "{ROOT}"))',
    "not the root": lambda x: f'(require-all (regex {q(x)}) (require-not (literal "/")))',
    "two expressions": lambda x: f'(require-all (regex {q(x)}) (regex "/"))'}
def rules(form, sets): return "".join(f"(deny {what} {form(x)})\n" for what, l in sets for x in l)
def layout(n, size=300):
    ps = [f"{random.choice(W)}-{random.choice(W)}-{i}" if i % 3 else f"group-{i%7}/{random.choice(W)}{i}" for i in range(n)]
    ts = [f"{p}-{random.choice(W)}" for p in ps]
    at = [f"{p}/.git/worktrees/{t.split('/')[-1]}" for p, t in zip(ps, ts)]
    return ps, ts, at, [("file-write*", ex(ps + ts, "/" + c(".mcp.json"), size)), ("file-write*", ex([p + "/.git" for p in ps], GIT, size)), ("file-write*", ex(ps + ts, "/" + c(".claude") + "(/|$)", size)),
        ("file-write*", ex(ts, "/" + c(".git") + "(/|$)", size)), ("file-write*", ex(at, TREE, size)), ("file-write-unlink", ex(ps + ts + [p + "/.git" for p in ps] + [p + "/.git/worktrees" for p in ps] + at, "$", size))]
for n in (150, 1000):
    for size in (100, 300, 700):
        random.seed(n); sets = layout(n, size)[3]
        for name, form in FORMS.items():
            if name == "together" and (n > 150 or size != 300): continue
            compiled(f"{n} projects and worktrees, {size}, {name}", rules(form, sets))
    show()
for n in (150, 1000):
    shutil.rmtree(os.path.dirname(ROOT), ignore_errors=True)
    random.seed(n); ps, ts, at, _ = layout(n)
    for p, t, a in zip(ps, ts, at):
        for d in (f"{p}/.git/hooks", f"{p}/.git/objects", a, t, f"{p}/sub/.git", f"{p}/.git/worktrees/new"): os.makedirs(f"{ROOT}/{d}")
        for f in (f"{p}/.git/config", f"{p}/.git/HEAD", f"{p}/.mcp.json", f"{t}/.git", f"{t}/.mcp.json", f"{a}/commondir", f"{a}/HEAD"): open(f"{ROOT}/{f}", "w").write("a")
    what = []
    for p, t, a in zip(ps, ts, at):
        what += [(k, f"{x}{y}", w) for k, x, y, w in (("open", p, "/.git/config", 0), ("make", p, "/.git/config.lock", 0), ("make", p, "/.git/.config.swp", 0), ("make", p, "/.git/COMMONDIR", 0), ("make", p, "/.git/hooks/new", 0), ("open", p, "/.mcp.json", 0), ("make", p, "/.mcp.json.tmp", 0),
            ("mkdir", p, "/.claude", 0), ("mkdir", p, "/.Claude", 0), ("open", t, "/.git", 0), ("open", t, "/.mcp.json", 0), ("open", a, "/commondir", 0), ("make", a, "/gitdir", 0), ("move", p, "", 0), ("move", t, "", 0), ("move", p, "/.git", 0), ("move", a, "", 0), ("move", p, "/.git/worktrees", 0),
            ("open", p, "/.git/HEAD", 1), ("make", p, "/.gitignore", 1), ("make", t, "/.gitignore", 1), ("make", p, "/.git/objects/config", 1), ("make", p, "/sub/.git/config", 1), ("make", p, "/sub/.mcp.json", 1), ("make", p, "/.git/worktrees/new/commondir", 1), ("move", p, "/.git/worktrees/new", 1), ("open", a, "/HEAD", 1), ("move", p, "/sub", 1))]
    say(f"{n} projects and worktrees, no rules:", run("", [("time", ROOT)])[0], "us for a file")
    for size in (100, 300, 700):
        random.seed(n); sets = layout(n, size)[3]
        for name, form in FORMS.items():
            if name == "together" and (n > 150 or size != 300): continue
            got, info = run(rules(form, sets), [(k, f"{ROOT}/{p}") for k, p, _ in what] + [("time", ROOT), ("time", f"{ROOT}/{ps[-1]}")])
            if got is None: say(f"{n}, {size}, {name}: {info}"); continue
            bad = [f"{k} {p} {g}" for (k, p, w), g in zip(what, got) if g != w]
            say(f"{n}, {size}, {name}: {got[-2:]} us for a file, " + ("ALL RIGHT" if not bad else f"{len(bad)} of {len(what)} wrong, such as {bad[:6]}"))
    show()

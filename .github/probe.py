import ctypes, platform, random, time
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
ROOT = "/Users/somebody/dev"
random.seed(1); W = "shop api web site admin billing mail docs tools infra mobile auth search data cloud proxy worker report import export".split()
def ex(l, end, size=300): return [f"^{ROOT}/({'|'.join(x)}){end}" for x in chunks([p.replace('.', '[.]') for p in l], size)]
GIT = "/(" + "|".join(map(c, ("config", "hooks", "commondir"))) + ")"
TREE = "/(" + "|".join(map(c, ("commondir", "gitdir", "config.worktree"))) + ")"
for n in (150, 400, 1000):
    ps = [f"{random.choice(W)}-{random.choice(W)}-{i}" if i % 3 else f"group-{i%7}/{random.choice(W)}{i}" for i in range(n)]
    ts = [f"{p}-{random.choice(W)}" for p in ps]
    say(f"--- {n} projects, with a worktree each")
    mcp = deny("file-write*", ex(ps + ts, "/" + c(".mcp.json")))
    git = deny("file-write*", ex([p + "/.git" for p in ps], GIT))
    missing = deny("file-write*", ex(ps + ts, "/" + c(".claude") + "(/|$)"))
    dot = deny("file-write*", ex(ts, "/" + c(".git") + "(/|$)"))
    tree = deny("file-write*", ex([f"{p}/.git/worktrees/{t.split('/')[-1]}" for p, t in zip(ps, ts)], TREE))
    frozen = deny("file-write-unlink", ex(ps + ts + [p + "/.git" for p in ps] + [p + "/.git/worktrees" for p in ps] + [f"{p}/.git/worktrees/{t.split('/')[-1]}" for p, t in zip(ps, ts)], "$"))
    compiled("mcp", mcp); compiled("git", git); compiled("claude", missing); compiled("dot", dot); compiled("tree", tree); compiled("frozen", frozen)
    compiled("mcp and git", mcp, git); compiled("all but frozen", mcp, git, missing, dot, tree); compiled("all", mcp, git, missing, dot, tree, frozen)
    names = f"^{ROOT}/([^./][^/]*/)*[.]({c('mcp.json')}|{c('claude')}(/|$)|{c('git')}{GIT})"
    place = ex(ps + ts, "/[.]")
    compiled("place and name", both("file-write*", place, names)); compiled("any place and name", any_("file-write*", place, names)); compiled("place alone", deny("file-write*", place))
    small = deny("file-write-unlink", ex(ps + ts, "(/[.]git(/worktrees(/[^/]+)?)?)?$"))
    compiled("frozen, short", small)
    compiled("place and name, dot, tree, frozen short", any_("file-write*", place, names), dot, tree, small)
    for size in (60, 900): compiled(f"git in pieces of {size}", deny("file-write*", ex([p + "/.git" for p in ps], GIT, size)))
    compiled("git, literals for the place", '(deny file-write* (require-all (require-any ' + " ".join(f'(subpath "{ROOT}/{p}/.git")' for p in ps) + f') (regex {q("/[.]git" + GIT)})))')
    show()

#!/usr/bin/env python3
# Compare TinyGo's LLVM declarations of C functions against clang's
# declarations from the target's real C headers and TinyGo's own C files.
import argparse, json, os, re, subprocess, sys, tempfile

HEADERS = """stdio.h stdlib.h string.h unistd.h fcntl.h errno.h time.h signal.h
dirent.h sched.h setjmp.h stdint.h sys/types.h sys/stat.h sys/time.h
sys/mman.h sys/random.h sys/auxv.h sys/wait.h sys/resource.h sys/ioctl.h
sys/socket.h sys/uio.h sys/utsname.h sys/statfs.h sys/syscall.h pthread.h
spawn.h poll.h pwd.h grp.h termios.h netdb.h dlfcn.h link.h stdatomic.h""".split()

DECL = re.compile(r'^(declare|define)\s+(.*?)\s*@("[^"]+"|[\w.$]+)\((.*)\)(.*)$')
DROP_ATTRS = {"noundef", "nonnull", "readonly", "writeonly", "readnone",
              "nocapture", "noalias", "returned", "dso_local", "local_unnamed_addr",
              "hidden", "internal", "noinline", "nofree", "nosync", "nounwind",
              "willreturn", "optsize", "noreturn", "inreg", "immarg", "dllimport", "extern_weak"}

def split_top(s):
    out, depth, cur = [], 0, ""
    for ch in s:
        if ch in "({[<":
            depth += 1
        elif ch in ")}]>":
            depth -= 1
        if ch == "," and depth == 0:
            out.append(cur.strip()); cur = ""
        else:
            cur += ch
    if cur.strip():
        out.append(cur.strip())
    return out

def parse_type(tok):
    # Return (type, set of ABI attrs) for one param or return string.
    tok = re.sub(r'\b(dereferenceable(_or_null)?|align|range|captures|memory|nofpclass)\s*\([^()]*(\([^()]*\)[^()]*)*\)', '', tok)
    tok = re.sub(r'%[\w.]+$', '', tok).strip()  # param name
    words = tok.split()
    attrs, typ = set(), []
    i = 0
    while i < len(words):
        w = words[i]
        if w in ("signext", "zeroext", "sret", "byval", "inalloca"):
            attrs.add(w)
        elif w.startswith(("sret(", "byval(")):
            attrs.add(w.split("(")[0])
        elif w in DROP_ATTRS or w.startswith("#"):
            pass
        else:
            typ.append(w)
        i += 1
    return " ".join(typ), attrs

def parse_decl(line):
    m = DECL.match(line.strip())
    if not m:
        return None
    _, ret, name, params, _ = m.groups()
    name = name.strip('"')
    if name.startswith("\\01_"):
        name = name[4:]
    ret_words = [w for w in ret.split() if w not in DROP_ATTRS and not w.startswith(("dso_", "hidden"))]
    rtype, rattrs = parse_type(" ".join(ret_words))
    plist = split_top(params)
    variadic = bool(plist) and plist[-1] == "..."
    if variadic:
        plist = plist[:-1]
    ps = [parse_type(p) for p in plist]
    return {"name": name, "ret": (rtype, rattrs), "params": ps, "variadic": variadic, "raw": line.strip()}

def run(cmd, **kw):
    return subprocess.run(cmd, capture_output=True, text=True, **kw)

def clang_ir(clang, triple, cflags, src, suffix=".c"):
    with tempfile.NamedTemporaryFile("w", suffix=suffix, delete=False) as f:
        f.write(src)
        path = f.name
    r = run([clang, "--target=" + triple, "-S", "-emit-llvm", "-O0", "-o", "-", "-w"] + cflags + [path])
    os.unlink(path)
    return r

def header_decl(clang, triple, cflags, headers, name):
    inc = "".join("#if __has_include(<%s>)\n#include <%s>\n#endif\n" % (h, h) for h in headers)
    # musl redirects some names to time64 symbols, e.g. clock_gettime to __clock_gettime64.
    for probe in dict.fromkeys([name, re.sub(r'^__(\w+?)(_time)?64$', r'\1', name)]):
        src = "#define _GNU_SOURCE 1\n" + inc + "void *volatile tinygo_abi_probe = (void *)&%s;\n" % probe
        r = clang_ir(clang, triple, cflags, src)
        if r.returncode != 0:
            continue
        for line in r.stdout.splitlines():
            if line.startswith("declare") and "@llvm." not in line:
                d = parse_decl(line)
                if d is None:
                    continue
                d["name"] = name
                return d
    return None

def cfile_defs(clang, triple, cflags, files, root):
    defs = {}
    for f in files:
        p = os.path.join(root, f)
        if not p.endswith(".c"):
            continue
        r = run([clang, "--target=" + triple, "-S", "-emit-llvm", "-O0", "-o", "-", "-w"] + cflags + [p])
        if r.returncode != 0:
            print("warn: cannot compile %s: %s" % (f, r.stderr.strip().splitlines()[-1:]), file=sys.stderr)
            continue
        for line in r.stdout.splitlines():
            if line.startswith(("define", "declare")):
                d = parse_decl(line)
                if d and d["name"] not in defs:
                    d["src"] = f
                    defs[d["name"]] = d
    return defs

def fmt(d):
    ps = ", ".join((" ".join(sorted(a)) + " " + t).strip() for t, a in d["params"])
    if d["variadic"]:
        ps += ", ..."
    ra = " ".join(sorted(d["ret"][1]))
    return "%s%s(%s)" % ((ra + " ") if ra else "", d["ret"][0], ps)

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--go", required=True)
    ap.add_argument("--clang", required=True)
    ap.add_argument("--triple", required=True)
    ap.add_argument("--ptrsize", type=int, required=True)
    ap.add_argument("--cflags", default="[]")
    ap.add_argument("--cfiles", default="[]")
    ap.add_argument("--root", required=True)
    ap.add_argument("--headers", default="")
    ap.add_argument("--asm", default="")
    a = ap.parse_args()
    cflags = json.loads(a.cflags)
    headers = a.headers.split() if a.headers else HEADERS
    ptrint = "i%d" % (a.ptrsize * 8)

    go = {}
    for line in open(a.go):
        d = parse_decl(line)
        if d and re.fullmatch(r'[A-Za-z_]\w*', d["name"]):
            # Darwin trampolines take the address of a bare "void @name()".
            bare = d["ret"][0] == "void" and not d["params"]
            if bare and d["name"] in go:
                continue
            if d["name"] in go and go[d["name"]].get("bare"):
                del go[d["name"]]
            d["bare"] = bare
            go[d["name"]] = d
    local = cfile_defs(a.clang, a.triple, cflags, json.loads(a.cfiles), a.root)

    bad = warn = ok = 0
    missing = []
    for name in sorted(go):
        g = go[name]
        c = local.get(name) or header_decl(a.clang, a.triple, cflags, headers, name)
        if c is None:
            missing.append(name)
            continue
        problems, notes = [], []
        if g.get("bare") and (c["params"] or c["ret"][0] != "void"):
            # Darwin syscall trampolines only take the address of the function.
            warn += 1
            print("NOTE     %s [%s]: Go uses only the address\n    C:  %s" % (name, c.get("src", "header"), fmt(c)))
            continue
        def cmp(label, gt, ct):
            (gty, gat), (cty, cat) = gt, ct
            if gty != cty:
                same = {gty, cty} <= {"ptr", ptrint} or (label == "return" and gty in ("", "void") and cty.startswith("i"))
                (notes if same else problems).append("%s: Go %s, C %s" % (label, gty or "void", cty or "void"))
            ext = cat & {"signext", "zeroext"}
            if ext and not (gat & ext):
                problems.append("%s: C has %s, Go has %s" % (label, "/".join(sorted(ext)), "/".join(sorted(gat & {"signext","zeroext"})) or "none"))
            for k in ("sret", "byval"):
                if (k in gat) != (k in cat):
                    problems.append("%s: %s differs" % (label, k))
        cmp("return", g["ret"], c["ret"])
        if len(g["params"]) != len(c["params"]):
            problems.append("param count: Go %d, C %d" % (len(g["params"]), len(c["params"])))
        else:
            for i, (gp, cp) in enumerate(zip(g["params"], c["params"])):
                cmp("param %d" % (i + 1), gp, cp)
        if c["variadic"]:
            notes.append("C is variadic")
        src = c.get("src", "header")
        if problems:
            bad += 1
            print("MISMATCH %s [%s]\n    Go: %s\n    C:  %s\n    %s" % (name, src, fmt(g), fmt(c), "; ".join(problems + notes)))
        elif notes:
            warn += 1
            print("NOTE     %s [%s]: %s\n    Go: %s\n    C:  %s" % (name, src, "; ".join(notes), fmt(g), fmt(c)))
        else:
            ok += 1
    asm = set(a.asm.split())
    print("defined in assembly, not checked: %s" % " ".join(n for n in missing if n in asm))
    missing = [n for n in missing if n not in asm]
    print("\n%d match, %d note, %d mismatch, %d with no C prototype: %s" % (ok, warn, bad, len(missing), " ".join(missing)))

main()

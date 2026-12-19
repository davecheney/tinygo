#!/usr/bin/env python3
# Compare the layout of Go structs that TinyGo passes to C against the C
# structs from the target's headers. Both sides come from LLVM debug metadata.
import argparse, json, os, re, subprocess, sys, tempfile

# (GOOS list, Go type, C type, extra headers)
PAIRS = [
    (["linux", "darwin"], "runtime.timespec", "struct timespec", []),
    (["linux", "darwin"], "os.spawnAttr", "posix_spawnattr_t", []),
    (["linux", "darwin"], "os.spawnFileActions", "posix_spawn_file_actions_t", []),
    (["wasip1"], "syscall.Stat_t", "struct stat", []),
    (["wasip1", "darwin"], "syscall.Timespec", "struct timespec", []),
    (["wasip1", "darwin"], "syscall.Dirent", "struct dirent", []),
    (["wasip3"], "runtime.libcTimespec", "struct timespec", []),
    (["windows"], "runtime.systeminfo", "SYSTEM_INFO", []),
    (["windows"], "runtime.startupInfo", "_startupinfo", ["internal.h"]),
    (None, "runtime.libgc_prof_stats", "struct GC_prof_stats_s", []),
    (["darwin"], "syscall.Stat_t", "struct stat", []),
    (["darwin"], "syscall.Timeval", "struct timeval", []),
    (["darwin"], "syscall.Rusage", "struct rusage", []),
    (["darwin"], "syscall.Rlimit", "struct rlimit", []),
    (["darwin"], "syscall.Statfs_t", "struct statfs", ["sys/mount.h"]),
    (["darwin"], "syscall.Kevent_t", "struct kevent", ["sys/event.h"]),
]

NODE = re.compile(r'^!(\d+) = (?:distinct )?!(DI\w+)\((.*)\)\s*$')
LIST = re.compile(r'^!(\d+) = (?:distinct )?!\{(.*)\}\s*$')
KV = re.compile(r'(\w+): ("(?:[^"\\]|\\.)*"|![0-9]+|[^,]+)')

def parse_md(text):
    nodes, lists = {}, {}
    for line in text.splitlines():
        m = NODE.match(line)
        if m:
            kv = {k: v.strip() for k, v in KV.findall(m.group(3))}
            kv["_kind"] = m.group(2)
            nodes[m.group(1)] = kv
            continue
        m = LIST.match(line)
        if m:
            lists[m.group(1)] = re.findall(r'!(\d+)', m.group(2))
    return nodes, lists

def ref(v):
    return v[1:] if v and v.startswith("!") and v[1:].isdigit() else None

def unq(v):
    return v[1:-1] if v and v.startswith('"') else v

class MD:
    def __init__(self, text):
        self.nodes, self.lists = parse_md(text)

    def resolve(self, r):
        # Follow typedefs and qualifiers to the real type.
        while r:
            n = self.nodes.get(r)
            if n is None:
                return None, None
            if n["_kind"] == "DIDerivedType" and n.get("tag") in ("DW_TAG_typedef", "DW_TAG_const_type", "DW_TAG_volatile_type", "DW_TAG_atomic_type"):
                r = ref(n.get("baseType"))
                continue
            return r, n
        return None, None

    def flatten(self, r, base, path, out):
        # Leaves are (offset bits, size bits, path, kind, encoding).
        r, n = self.resolve(r)
        if n is None:
            return
        if n["_kind"] == "DICompositeType" and n.get("tag") == "DW_TAG_structure_type":
            for e in self.lists.get(ref(n.get("elements")), []):
                m = self.nodes.get(e)
                if not m or m.get("tag") != "DW_TAG_member":
                    continue
                off = base + int(m.get("offset", "0"))
                name = unq(m.get("name", '""'))
                size = int(m.get("size", "0"))
                br, bn = self.resolve(ref(m.get("baseType")))
                if bn and bn["_kind"] == "DICompositeType" and bn.get("tag") == "DW_TAG_structure_type":
                    self.flatten(br, off, path + [name], out)
                else:
                    kind, enc = "other", None
                    if bn:
                        if bn["_kind"] == "DIBasicType":
                            kind, enc = "basic", bn.get("encoding")
                        elif bn.get("tag") == "DW_TAG_pointer_type":
                            kind = "pointer"
                        elif bn.get("tag") == "DW_TAG_array_type":
                            kind = "array"
                        elif bn.get("tag") == "DW_TAG_union_type":
                            kind = "union"
                        if not size:
                            size = int(bn.get("size", "0"))
                    out.append((off, size, ".".join(path + [name]), kind, enc))
        else:
            out.append((base, int(n.get("size", "0")), ".".join(path) or "(value)", "other", n.get("encoding")))

    def size(self, r):
        _, n = self.resolve(r)
        return int(n.get("size", "0")) if n else 0

    def go_type(self, name):
        for k, n in self.nodes.items():
            if n["_kind"] == "DIDerivedType" and n.get("tag") == "DW_TAG_typedef" and unq(n.get("name")) == name:
                return k
        return None

    def global_type(self, name):
        for n in self.nodes.values():
            if n["_kind"] == "DIGlobalVariable" and unq(n.get("name")) == name:
                return ref(n.get("type"))
        return None

def is_pad(name):
    last = name.split(".")[-1]
    return last == "_" or last.startswith(("X__", "Pad_", "_", "anon"))

def compare(gmd, gr, cmd, cr):
    gl, cl = [], []
    gmd.flatten(gr, 0, [], gl)
    cmd.flatten(cr, 0, [], cl)
    problems, notes = [], []
    gs, cs = gmd.size(gr), cmd.size(cr)
    if gs != cs:
        problems.append("size: Go %d bytes, C %d bytes" % (gs // 8, cs // 8))
    cmap = {}
    for c in cl:
        cmap.setdefault((c[0], c[1]), []).append(c)
    for g in gl:
        if g[1] == 0:
            continue
        hit = cmap.get((g[0], g[1]))
        if hit:
            if g[3] == "basic" and hit[0][3] == "basic" and g[4] and hit[0][4]:
                gs_ = "signed" in g[4]
                cs_ = "signed" in hit[0][4] and "unsigned" not in hit[0][4]
                gs_ = gs_ and "unsigned" not in g[4]
                if gs_ != cs_:
                    notes.append("%s: Go %s, C %s %s" % (g[2], g[4], hit[0][2], hit[0][4]))
            continue
        inside = [c for c in cl if c[0] <= g[0] and g[0] + g[1] <= c[0] + c[1] and c[3] in ("array", "union", "other")]
        overlap = [c for c in cl if c[0] < g[0] + g[1] and g[0] < c[0] + c[1]]
        within = overlap and all(g[0] <= c[0] and c[0] + c[1] <= g[0] + g[1] for c in overlap)
        if within and len(overlap) > 1 and (g[3] == "array" or is_pad(g[2]) or "reserved" in g[2].lower()):
            # A Go reserved array can span C fields that a newer SDK added.
            notes.append("%s (offset %d, %d bytes) covers C %s" % (g[2], g[0] // 8, g[1] // 8, ", ".join(c[2] for c in overlap)))
        elif len(overlap) == 1 and g[0] <= overlap[0][0] and overlap[0][0] + overlap[0][1] <= g[0] + g[1]:
            # Padding has no DWARF member, for example the unnamed bit-field next to tv_nsec in musl.
            c = overlap[0]
            notes.append("%s (offset %d, %d bytes) covers C %s (offset %d, %d bytes) and padding" % (g[2], g[0] // 8, g[1] // 8, c[2], c[0] // 8, c[1] // 8))
        elif inside:
            notes.append("%s (offset %d, %d bytes) lies inside C %s" % (g[2], g[0] // 8, g[1] // 8, inside[0][2]))
        elif is_pad(g[2]):
            continue
        else:
            near = [c for c in cl if c[0] < g[0] + g[1] and g[0] < c[0] + c[1]]
            problems.append("%s at offset %d, %d bytes; C has %s" % (
                g[2], g[0] // 8, g[1] // 8,
                ", ".join("%s at %d, %d bytes" % (c[2], c[0] // 8, c[1] // 8) for c in near) or "nothing there"))
    for c in cl:
        if is_pad(c[2]) or c[1] == 0:
            continue
        covered = any(g[0] < c[0] + c[1] and c[0] < g[0] + g[1] for g in gl)
        if not covered:
            notes.append("C %s (offset %d, %d bytes) has no Go field" % (c[2], c[0] // 8, c[1] // 8))
    return problems, notes

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--goos", required=True)
    ap.add_argument("--bitcode", required=True, help="file with one package bitcode path per line")
    ap.add_argument("--clang", required=True)
    ap.add_argument("--dis", default="llvm-dis")
    ap.add_argument("--triple", required=True)
    ap.add_argument("--cflags", default="[]")
    ap.add_argument("--headers", default="")
    a = ap.parse_args()
    cflags = json.loads(a.cflags)
    headers = a.headers.split()

    pairs = [p for p in PAIRS if p[0] is None or a.goos in p[0]]
    want = {p[1] for p in pairs}
    found = {}
    for path in open(a.bitcode).read().split():
        if len(found) == len(want):
            break
        text = subprocess.run([a.dis, "-o", "-", path], capture_output=True, text=True).stdout
        if not any('"%s"' % w in text for w in want - set(found)):
            continue
        md = MD(text)
        for w in want - set(found):
            r = md.go_type(w)
            if r:
                found[w] = (md, r)

    ok = bad = 0
    absent = []
    for goos, gname, ctype, extra in pairs:
        if gname not in found:
            absent.append(gname)
            continue
        inc = "".join("#if __has_include(<%s>)\n#include <%s>\n#endif\n" % (h, h) for h in headers + extra)
        src = "#define _GNU_SOURCE 1\n" + inc + "%s tinygo_abi_probe;\n" % ctype
        with tempfile.NamedTemporaryFile("w", suffix=".c", delete=False) as f:
            f.write(src)
        r = subprocess.run([a.clang, "--target=" + a.triple, "-S", "-emit-llvm", "-O0", "-g", "-fstandalone-debug", "-w", "-o", "-"] + cflags + [f.name], capture_output=True, text=True)
        os.unlink(f.name)
        if r.returncode != 0:
            print("SKIP     %s: C %s does not compile: %s" % (gname, ctype, (r.stderr.strip().splitlines() or ["?"])[-1]))
            continue
        cmd = MD(r.stdout)
        cr = cmd.global_type("tinygo_abi_probe")
        gmd, gr = found[gname]
        problems, notes = compare(gmd, gr, cmd, cr)
        if problems:
            bad += 1
            print("MISMATCH %s vs %s\n    %s" % (gname, ctype, "\n    ".join(problems + notes)))
        else:
            ok += 1
            if notes:
                print("NOTE     %s vs %s\n    %s" % (gname, ctype, "\n    ".join(notes)))
    print("\nlayout: %d match, %d mismatch, %d Go types not in this build: %s" % (ok, bad, len(absent), " ".join(absent)))

main()

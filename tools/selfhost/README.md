# Self-hosted tinygo

The `self-host` branch on github.com/davecheney/tinygo holds the changes that
let tinygo build tinygo. It is a long running branch. Rebase it onto
`origin/dev` and drop each commit once its change lands upstream.

## Build the stages

Run on linux amd64 with the system LLVM:

    tools/selfhost/stages-linux.sh

Run on macOS arm64 with Homebrew LLVM:

    tools/selfhost/stages-macos.sh

| Stage | Built by | Output |
|-------|----------|--------|
| 1 | `go build` | `build/stage1/tinygo` |
| 2 | stage 1 | `build/stage2/tinygo` |
| 3 | stage 2 | `build/stage3/tinygo` |

`LLVM` selects the LLVM version (default 23, the minimum) and `OPT` the optimization level
for stages 2 and 3 (default `s`). Each script prints the version of each stage,
checks whether stage 2 and stage 3 are identical, and runs a hello program
with stage 3.

The macOS script builds stages 2 and 3 with copies of `go.bug.st/serial` and
`tinygo.org/x/go-llvm` in `build/selfhost-macos`. The serial copy does not use
IOKit, and the go-llvm copy does not pass `-Wl,` flags to ld.lld.

## Results

On odessa (Arch Linux, x86_64, system LLVM 23.1.7, go 1.27.5) with the
branch on dev `d3bfee962` and `-opt=s`:

| Stage | Built by | Time | Size |
|-------|----------|------|------|
| 1 | `go build` | not timed | 24,497,440 bytes |
| 2 | stage 1 | 1 min 32 s | 50,635,488 bytes |
| 3 | stage 2 | 2 min 9 s | 50,636,728 bytes |

Stages 2 and 3 report `built with tinygo` and the version of the stage before.
Each stage builds `testdata/cgo` for linux, wasip1 and cortex-m-qemu, and the
output of each program matches `out.txt`. Each stage also passes
`tinygo test -short hash/maphash` without `TestComparableAllocations`.

The stage 3 build takes longer than the stage 2 build. The cause is not known.

On macOS arm64 (Homebrew LLVM 23.1.8, go 1.27.5) at `58e7c094`, stage 2 takes
2 min 3 s and stage 3 takes 2 min 47 s. Stage 3 runs hello world.

## Build setup

- A new worktree needs its submodules and an `llvm-project` link for the
  compiler-rt sources. The Linux script uses `lib/bdwgc`, `lib/musl` and
  `src/net`. The cgo tests also use `lib/picolibc` and `lib/wasi-libc`.
- Stages 2 and 3 use `-libc=glibc`. The system `libLLVM.so` and `libclang.so`
  link to glibc, so tinygo cannot link them into a musl binary. With glibc,
  tinygo also uses the system headers in `/usr/include`, where Arch puts the
  LLVM headers.
- tinygo does not link the C++ runtime for cgo packages that contain C++, as
  `go build` does, so the scripts add it with `-extldflags`. The Linux script
  uses file names, because Arch has no `libgcc_s.so` link, only `libgcc_s.so.1`.
- Stage 1 uses `go build -a`. Go does not see changes to the system LLVM
  headers, so after an LLVM upgrade a cached go-llvm reports the old version
  and tinygo panics at startup with `incorrect build`.

## Stage 2 and stage 3 differ

On dev `d3bfee962` the two binaries are 1,240 bytes apart. The sizes of `.strtab`
(+1,224 bytes), `.debug_str` (+6) and `.debug_pubnames` (+9) differ. With the
`.llvm.NNN` suffixes removed, the 84,759 symbol names are the same in both
stages, so the `.strtab` change comes from the 1,310 ThinLTO suffixes. ThinLTO
gives local symbols a `.llvm.NNN` suffix, such as
`(*internal/task.Mutex).Unlock.llvm.6642387286999133842`, and the number
differs between the two builds.

Earlier builds also put the temporary directory of the cgo snippet files, such
as `/tmp/tinygo1513398767`, in the binary. Neither binary contains
such a path now.

Stage 2 and stage 3 will only be identical once the suffixes match. If
`go build` runs without VCS stamping, for example with
`GOFLAGS=-buildvcs=false`, stage 1 reports `0.46.0-dev` without the commit,
and stage 2 then differs from stage 3 in its version string too.

## Commits on the branch

The commits are in the order of the table, with the oldest first. A Linux build
needs only the commits marked `all`. The two struct ABI pull requests are the
stack [#7777](https://github.com/tinygo-org/tinygo/stack/7777).

| Commit | Needed for | Upstream |
|--------|------------|----------|
| cgo: use the C ABI for structs passed by value | all | [#7775](https://github.com/tinygo-org/tinygo/pull/7775), updates [#7760](https://github.com/tinygo-org/tinygo/issues/7760) |
| cgo: use the C ABI for structs in exported functions | all | [#7776](https://github.com/tinygo-org/tinygo/pull/7776), fixes [#7760](https://github.com/tinygo-org/tinygo/issues/7760) |
| hash/maphash: support Go 1.27 | all | [#7778](https://github.com/tinygo-org/tinygo/pull/7778), fixes [#5684](https://github.com/tinygo-org/tinygo/issues/5684) |
| cgo: link static inline and attributed static functions on macOS | macOS | no PR, fixes [#6296](https://github.com/tinygo-org/tinygo/issues/6296) |
| cgo: accept attributes on structs | macOS | no PR, updates [#6413](https://github.com/tinygo-org/tinygo/issues/6413) |
| tools/selfhost: add the stage build scripts and notes | all | branch only |

Why each change is needed:

- The goroutine stack is 64 kB by default. interp and the LLVM optimizer
  recurse deeper than that and overflow, so the stage scripts pass
  `-stack-size=1MB`. Stage 3 builds with 256 kB or more.
- TinyGo does not use the C ABI for structs passed by value ([#7760](https://github.com/tinygo-org/tinygo/issues/7760)).
  The libclang calls pass and return such structs, and libclang passes them to
  the exported visitor functions.
- Go 1.27 removed `maphash_purego.go`, so `hash/maphash` does not build with
  TinyGo without an override.

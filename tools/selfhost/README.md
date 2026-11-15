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

`LLVM` selects the LLVM version (default 23) and `OPT` the optimization level
for stages 2 and 3 (default `s`). Each script prints the version of each stage,
checks whether stage 2 and stage 3 are identical, and runs a hello program
with stage 3.

The macOS script builds stages 2 and 3 with copies of `go.bug.st/serial` and
`tinygo.org/x/go-llvm` in `build/selfhost-macos`. The serial copy does not use
IOKit, and the go-llvm copy does not pass `-Wl,` flags to ld.lld.

## Results

On odessa (Arch Linux, x86_64, system LLVM 23.1.5, go 1.27.5) at `741d60c7`
with `-opt=s`:

| Stage | Built by | Time | Size |
|-------|----------|------|------|
| 1 | `go build` | not timed | 23,687,184 bytes |
| 2 | stage 1 | 1 min 44 s | 48,896,504 bytes |
| 3 | stage 2 | 3 min 4 s | 48,897,680 bytes |

All three stages report `0.46.0-dev-741d60c7`. Stages 2 and 3 end with
`built with tinygo 0.46.0-dev-741d60c7`. Stage 3 runs hello world for linux
and for wasip1.

The stage 3 build takes longer than the stage 2 build. The cause is not known.

## Build setup

- A new worktree needs its submodules. The run at `f1dd3589` used
  `lib/bdwgc`, `lib/musl`, `lib/wasi-libc` and `src/net`.
- Stages 2 and 3 use `-libc=glibc`. The system `libLLVM.so` and `libclang.so`
  link to glibc, so tinygo cannot link them into a musl binary. With glibc,
  tinygo also uses the system headers in `/usr/include`, where Arch puts the
  LLVM headers.
- tinygo does not link the C++ runtime for cgo packages that contain C++, as
  `go build` does. `CGO_LDFLAGS="-lstdc++ -l:libgcc_s.so.1"` adds it. This
  needs the `CGO_LDFLAGS` commit on this branch. Arch has no `libgcc_s.so`
  link, only `libgcc_s.so.1`.
- Stage 1 uses `go build -a`. Go does not see changes to the system LLVM
  headers, so after an LLVM upgrade a cached go-llvm reports the old version
  and tinygo panics at startup with `incorrect build`.
- The Arch `llvmNN` packages for older LLVM need extra header and library
  paths. This branch does not add them.

## Stage 2 and stage 3 differ

At `741d60c7` the two binaries are 1,176 bytes apart. The sizes of `.strtab`
(+1,165 bytes), `.debug_str` (+6) and `.debug_pubnames` (+9) differ. With the
`.llvm.NNN` suffixes removed, the 83,684 symbol names are the same in both
stages, so the `.strtab` change comes from the 1,243 ThinLTO suffixes. ThinLTO
gives local symbols a `.llvm.NNN` suffix, such as
`(*internal/task.Mutex).Unlock.llvm.6642387286999133842`, and the number
differs between the two builds.

Earlier builds also put the temporary directory of the cgo snippet files, such
as `/tmp/tinygo1513398767`, in the binary. Neither binary at `741d60c7`
contains a `/tmp` path.

Stage 2 and stage 3 will only be identical once the suffixes match. If
`go build` runs without VCS stamping, for example with
`GOFLAGS=-buildvcs=false`, stage 1 reports `0.46.0-dev` without the commit,
and stage 2 then differs from stage 3 in its version string too.

## Commits on the branch

| Commit | Upstream |
|--------|----------|
| cgo: pass large libclang structs through pointers | no PR, works around [#4489](https://github.com/tinygo-org/tinygo/issues/4489) |
| hash/maphash: add a TinyGo version of the package | no PR, updates [#5684](https://github.com/tinygo-org/tinygo/issues/5684) |
| runtime: make comparablehash use the seed for a value with no bytes | no PR, updates [#5684](https://github.com/tinygo-org/tinygo/issues/5684) |
| loader: apply CGO_* flags only to program packages | pushed as [davecheney/tinygo cgo-flags-stdlib](https://github.com/davecheney/tinygo/tree/cgo-flags-stdlib), fixes [#6316](https://github.com/tinygo-org/tinygo/issues/6316) |
| loader: support CGO_LDFLAGS | no PR, needs rework, fixes [#6276](https://github.com/tinygo-org/tinygo/issues/6276) |
| cgo: link static inline and attributed static functions on macOS | no PR, fixes [#6296](https://github.com/tinygo-org/tinygo/issues/6296) |
| cgo: accept attributes on structs | no PR, updates [#6413](https://github.com/tinygo-org/tinygo/issues/6413) |
| tools/selfhost: add the stage build scripts and notes | branch only |

Why each change is needed:

- The goroutine stack is 64 kB by default. interp and the LLVM optimizer
  recurse deeper than that and overflow, so the stage scripts pass
  `-stack-size=1MB`. Stage 3 builds with 256 kB or more.
- TinyGo does not lower structs larger than 16 bytes to the C ABI ([#4489](https://github.com/tinygo-org/tinygo/issues/4489)), so
  libclang calls that pass such structs by value crash.
- Go 1.27 removed `maphash_purego.go`, so `hash/maphash` does not build with
  TinyGo without an override.

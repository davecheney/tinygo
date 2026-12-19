#!/bin/bash
# Compare TinyGo's declarations of C functions and structs with the target's C headers.
# usage: run.sh <goos/goarch>...  (run from the TinyGo root; set TINYGO, CLANG, LLVM_DIS, WORK as needed)
set -u
ROOT=$(pwd)
HERE=$(cd "$(dirname "$0")" && pwd)
TINYGO=${TINYGO:-$ROOT/build/tinygo}
CLANG=${CLANG:-clang}
LLVM_DIS=${LLVM_DIS:-llvm-dis}
WORK=${WORK:-$(mktemp -d)}
export TINYGOROOT=$ROOT

HDR="stdio.h stdlib.h string.h unistd.h fcntl.h errno.h time.h signal.h dirent.h sched.h setjmp.h stdint.h sys/types.h sys/stat.h sys/time.h sys/mman.h sys/random.h sys/auxv.h sys/wait.h sys/resource.h sys/ioctl.h sys/socket.h sys/uio.h sys/utsname.h sys/statfs.h sys/syscall.h pthread.h spawn.h poll.h pwd.h grp.h termios.h netdb.h dlfcn.h link.h gc.h gc/gc_typed.h gc/gc_mark.h gc/gc_inline.h"
status=0

for t in "$@"; do
	os=${t%/*}; arch=${t#*/}; tag=$os-$arch
	export XDG_CACHE_HOME=$WORK/cache/$tag
	mkdir -p "$XDG_CACHE_HOME/tinygo"
	rm -f "$XDG_CACHE_HOME"/tinygo/pkg-*
	info=$(GOOS=$os GOARCH=$arch "$TINYGO" info -json) || { echo "== $tag: tinygo info failed"; status=2; continue; }
	field() { echo "$info" | python3 -I -c "import json,sys; d=json.load(sys.stdin); print($1)"; }
	triple=$(field 'd["llvm_triple"]')
	libc=$(field 'd["target"].get("libc","")')
	cfiles=$(field 'json.dumps(d["target"].get("extra-files",[])+["src/runtime/gc_boehm.c"])')
	if ! (cd "$HERE/probe" && GOOS=$os GOARCH=$arch "$TINYGO" build -o "$WORK/bin-$tag" .) >"$WORK/build-$tag.log" 2>&1; then
		# A link failure still leaves the package bitcode to check.
		grep -q 'linker could not find symbol' "$WORK/build-$tag.log" || { echo "== $tag: build failed"; tail -3 "$WORK/build-$tag.log"; status=2; continue; }
	fi
	ls "$XDG_CACHE_HOME"/tinygo/pkg-*.bc > "$WORK/pkgs-$tag.txt"
	for f in $(cat "$WORK/pkgs-$tag.txt"); do "$LLVM_DIS" -o - "$f"; done 2>/dev/null \
		| grep '^declare' | grep -v '@llvm\.' | sed -E 's/ #[0-9]+$//' | sort -u > "$WORK/go-$tag.txt"

	lib=$(ls -d "$XDG_CACHE_HOME"/tinygo/$libc-* 2>/dev/null | grep -v '\.lock$' | head -1)
	hdr=$HDR
	case $libc in
	musl)
		ma=$(echo "$triple" | cut -d- -f1); case $ma in arm*) ma=arm;; esac
		cf=(-nostdlibinc -isystem "$lib/include" -isystem "$ROOT/lib/musl/arch/$ma" -isystem "$ROOT/lib/musl/arch/generic" -isystem "$ROOT/lib/musl/include");;
	wasi-libc)
		cf=(-nostdlibinc -isystem "$lib/include" -D_WASI_EMULATED_SIGNAL -D_WASI_EMULATED_PROCESS_CLOCKS -D_WASI_EMULATED_GETPID -D_WASI_EMULATED_MMAN)
		hdr=$(echo "$hdr" | sed 's#sys/auxv.h##; s#sys/statfs.h##');;
	darwin-libSystem)
		cf=(-nostdlibinc -isystem "$ROOT/lib/macos-minimal-sdk/src/usr/include")
		hdr=$(echo "$hdr" | sed 's#poll.h##; s#termios.h##');;
	mingw-w64)
		cf=(-nostdlibinc -isystem "$lib/include" -isystem "$ROOT/lib/mingw-w64/mingw-w64-headers/crt" -isystem "$ROOT/lib/mingw-w64/mingw-w64-headers/include" -isystem "$ROOT/lib/mingw-w64/mingw-w64-headers/defaults/include" -I "$ROOT/lib/mingw-w64/mingw-w64-crt/include" -D_UCRT -D_WIN32_WINNT=0x0a00)
		hdr="windows.h $hdr";;
	*)
		echo "== $tag: libc $libc not supported"; status=2; continue;;
	esac
	cf+=(-I "$ROOT/lib/bdwgc/include" -I "$ROOT/src")
	ps=4; case $arch in amd64|arm64) ps=8;; esac
	cfj=$(python3 -I -c 'import json,sys; print(json.dumps(sys.argv[1:]))' "${cf[@]}")
	asm=$(cat "$ROOT"/src/runtime/*.S "$ROOT"/src/internal/task/*.S 2>/dev/null | grep -oE '^\s*\.global\s+\w+' | awk '{print $2}' | sort -u | tr '\n' ' ')

	echo "== $tag ($triple, $libc)"
	python3 -I "$HERE/check.py" --go "$WORK/go-$tag.txt" --clang "$CLANG" --triple "$triple" --ptrsize $ps \
		--cflags "$cfj" --cfiles "$cfiles" --root "$ROOT" --headers "$hdr" --asm "$asm" > "$WORK/report-$tag.txt" 2>"$WORK/report-$tag.err" || status=2
	python3 -I "$HERE/layout.py" --goos "$os" --bitcode "$WORK/pkgs-$tag.txt" --clang "$CLANG" --dis "$LLVM_DIS" --triple "$triple" \
		--cflags "$cfj" --headers "$hdr" >> "$WORK/report-$tag.txt" 2>>"$WORK/report-$tag.err" || status=2
	cat "$WORK/report-$tag.txt"
	grep -q '^MISMATCH' "$WORK/report-$tag.txt" && [ $status = 0 ] && status=1
done
echo "reports in $WORK"
exit $status

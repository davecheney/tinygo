package builder

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"tinygo.org/x/go-llvm"
)

func parseTestIR(t *testing.T, ctx llvm.Context, ir string) llvm.Module {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mod.ll")
	if err := os.WriteFile(path, []byte(ir), 0o600); err != nil {
		t.Fatal(err)
	}
	buf, err := llvm.NewMemoryBufferFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := ctx.ParseIR(buf)
	if err != nil {
		t.Fatal(err)
	}
	return mod
}

// calledResult returns the constant returned by the function that caller calls.
func calledResult(t *testing.T, mod llvm.Module, caller string) int64 {
	t.Helper()
	fn := mod.NamedFunction(caller)
	if fn.IsNil() {
		t.Fatalf("function %s not found", caller)
	}
	call := fn.FirstBasicBlock().FirstInstruction()
	callee := call.CalledValue()
	ret := callee.FirstBasicBlock().FirstInstruction()
	return ret.Operand(0).SExtValue()
}

func TestLinkPackageModule(t *testing.T) {
	tests := []struct {
		name   string
		helper string
		want   []int64
	}{
		{name: "internal", helper: "internal", want: []int64{1, 2, 3}},
		{name: "private", helper: "private", want: []int64{1, 2, 3}},
		// An external duplicate keeps the first definition.
		{name: "external", helper: "", want: []int64{1, 1, 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := llvm.NewContext()
			defer ctx.Dispose()
			mod := ctx.NewModule("main")
			defer mod.Dispose()
			linker := llvm.NewLinker(mod)
			defer linker.Dispose()

			pkgs := []string{"a", "b", "c"}
			for i, pkg := range pkgs {
				ir := fmt.Sprintf("define %s i32 @helper() {\n  ret i32 %d\n}\n\n"+
					"define i32 @%s() {\n  %%r = call i32 @helper()\n  ret i32 %%r\n}\n", tc.helper, i+1, pkg)
				if err := linkPackageModule(linker, mod, parseTestIR(t, ctx, ir)); err != nil {
					t.Fatal(err)
				}
			}
			if err := llvm.VerifyModule(mod, llvm.ReturnStatusAction); err != nil {
				t.Fatal(err)
			}
			for i, pkg := range pkgs {
				if got := calledResult(t, mod, pkg); got != tc.want[i] {
					t.Errorf("%s calls helper returning %d, want %d", pkg, got, tc.want[i])
				}
			}
		})
	}
}

func TestDiscardUnusedSymbols(t *testing.T) {
	ctx := llvm.NewContext()
	defer ctx.Dispose()
	pkgMods := []llvm.Module{
		parseTestIR(t, ctx, `
define hidden void @runtime.init() { ret void }
define hidden void @runtime.unused() { ret void }
define hidden void @lib.duplicate() { ret void }`),
		parseTestIR(t, ctx, `
@lib.usedVar = hidden global i32 1
@lib.unusedVar = hidden global i32 1
define hidden void @lib.init() { ret void }
define hidden void @lib.Used() {
  call void @lib.helper()
  ret void
}
define hidden void @lib.helper() {
  store i32 2, ptr @lib.usedVar
  ret void
}
define hidden void @lib.unused() { ret void }
define hidden void @lib.duplicate() { unreachable }
define void @lib_exported() { ret void }`),
		parseTestIR(t, ctx, `
declare void @lib.Used()
define hidden void @main.init() {
  call void @lib.Used()
  ret void
}`),
	}
	mod := ctx.NewModule("main")
	defer mod.Dispose()
	linker := llvm.NewLinker(mod)
	defer linker.Dispose()
	discardUnusedSymbols(pkgMods, []string{"runtime.init", "lib.init", "main.init"})
	for _, pkgMod := range pkgMods {
		if err := linkPackageModule(linker, mod, pkgMod); err != nil {
			t.Fatal(err)
		}
	}
	if err := llvm.VerifyModule(mod, llvm.ReturnStatusAction); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"runtime.init":   true,
		"runtime.unused": true,
		"lib.init":       true,
		"lib.Used":       true,
		"lib.helper":     true,
		"lib.unused":     false,
		"lib.duplicate":  true,
		"lib_exported":   true,
		"main.init":      true,
	} {
		if got := !mod.NamedFunction(name).IsNil(); got != want {
			t.Errorf("function %s in module: %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{"lib.usedVar": true, "lib.unusedVar": false} {
		if got := !mod.NamedGlobal(name).IsNil(); got != want {
			t.Errorf("global %s in module: %v, want %v", name, got, want)
		}
	}
	// The definition from the first package has a return instruction.
	if block := mod.NamedFunction("lib.duplicate").FirstBasicBlock(); block.LastInstruction().IsAReturnInst().IsNil() {
		t.Error("the linker did not keep the first definition of lib.duplicate")
	}
}

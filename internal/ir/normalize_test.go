package ir

import "testing"

func TestNormalizeWasiTriple(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{`target triple = "wasm32-unknown-wasi"`, `target triple = "wasm32-unknown-wasip1"`},
		{`target triple = "wasm32-unknown-wasip1"`, `target triple = "wasm32-unknown-wasip1"`},
		{`target triple = "wasm32-unknown-wasip2"`, `target triple = "wasm32-unknown-wasip2"`},
		{`target triple = "wasm32-unknown-unknown"`, `target triple = "wasm32-unknown-unknown"`},
	} {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The pairs are LLVM 23.1.5 and LLVM 22 'opt -S' output for the same
// constants.
func TestNormalizeFPSpecial(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"float +snan(0x1)", "float 0x7FF0000020000000"},
		{"float +snan(0x3FFFFF)", "float 0x7FF7FFFFE0000000"},
		{"float +qnan", "float 0x7FF8000000000000"},
		{"float +nan(0x1)", "float 0x7FF8000020000000"},
		{"float -nan(0x1)", "float 0xFFF8000020000000"},
		{"float -qnan", "float 0xFFF8000000000000"},
		{"float -snan(0x1)", "float 0xFFF0000020000000"},
		{"float +inf", "float 0x7FF0000000000000"},
		{"float -inf", "float 0xFFF0000000000000"},
		{"double +snan(0x1)", "double 0x7FF0000000000001"},
		{"double +snan(0x7FFFFFFFFFFFF)", "double 0x7FF7FFFFFFFFFFFF"},
		{"double +qnan", "double 0x7FF8000000000000"},
		{"double +nan(0x1)", "double 0x7FF8000000000001"},
		{"double -qnan", "double 0xFFF8000000000000"},
		{"double -snan(0x1)", "double 0xFFF0000000000001"},
		{"double +inf", "double 0x7FF0000000000000"},
		{"double -inf", "double 0xFFF0000000000000"},
		{"half +snan(0x1)", "half 0xH7C01"},
		{"half +qnan", "half 0xH7E00"},
		{"half +inf", "half 0xH7C00"},
		{"bfloat +snan(0x1)", "bfloat 0xR7F81"},
		{"bfloat +qnan", "bfloat 0xR7FC0"},
		{"<2 x float> <float +snan(0x1), float 1.000000e+00>", "<2 x float> <float 0x7FF0000020000000, float 1.000000e+00>"},
		{"{ float, i32 } { float +snan(0x1), i32 1 }", "{ float, i32 } { float 0x7FF0000020000000, i32 1 }"},
		{"float 0x7FF0000020000000", "float 0x7FF0000020000000"},
		{"float 1.000000e+00", "float 1.000000e+00"},
	} {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The LLVM 23 spellings come from TestCompiler output, and the LLVM 22
// spellings from the golden files.
func TestNormalizeLLVM23Canonical(t *testing.T) {
	const wasm = `target datalayout = "e-m:e-p:32:32-p10:8:8-p20:8:8-i64:64-i128:128-n32:64-S128-ni:1:10:20"` + "\n"
	const types = "%main.pair = type { i32, %runtime._string, %runtime._interface }\n" +
		"%runtime._string = type { ptr, i32 }\n" +
		"%runtime._interface = type { ptr, ptr }\n"
	for _, tc := range []struct {
		name, llvm22, llvm23 string
	}{
		{"float bits",
			"  %withinmax = fcmp ole float %v, 0x41EFFFFFE0000000\n  ret float 0x41F0000000000000\n",
			"  %withinmax = fcmp ole float %v, f0x4F7FFFFF\n  ret float f0x4F800000\n"},
		{"GEP over a scalar",
			wasm + "  %0 = getelementptr inbounds i32, ptr %ints.data, i32 %index\n",
			wasm + "  %0 = getelementptr inbounds [4 x i8], ptr %ints.data, i32 %index\n"},
		{"GEP over a named struct",
			wasm + types + "  %1 = getelementptr inbounds nuw %main.pair, ptr %p, i32 %i\n",
			wasm + "  %1 = getelementptr inbounds nuw [20 x i8], ptr %p, i32 %i\n"},
		{"GEP over a byte",
			wasm + "  %2 = getelementptr inbounds i8, ptr %p, i32 %i\n",
			wasm + "  %2 = getelementptr inbounds i8, ptr %p, i32 %i\n"},
		{"add flags",
			"  %8 = add i32 %2, 1\n  %9 = sub nsw i32 %8, 1\n",
			"  %8 = add nuw i32 %2, 1\n  %9 = sub nuw nsw i32 %8, 1\n"},
		{"attribute groups",
			"declare void @llvm.lifetime.start.p0(ptr captures(none)) #8\n" +
				"declare void @llvm.memcpy.p0.p0.i32(ptr, ptr, i32, i1 immarg) #2\n" +
				"  call void @f() #9\n" +
				"attributes #2 = { nocallback nofree nounwind willreturn memory(argmem: readwrite) }\n" +
				"attributes #8 = { nocallback nofree nosync nounwind willreturn memory(argmem: readwrite) }\n" +
				"attributes #9 = { nounwind }\n",
			"declare void @llvm.lifetime.start.p0(ptr captures(none)) #2\n" +
				"declare void @llvm.memcpy.p0.p0.i32(ptr, ptr, i32, i1 immarg) #2\n" +
				"  call void @f() #8\n" +
				"attributes #2 = { nocallback nofree nounwind willreturn memory(argmem: readwrite) }\n" +
				"attributes #8 = { nounwind }\n"},
	} {
		if diff := Diff(tc.llvm22, tc.llvm23); diff != "" {
			t.Errorf("%s: LLVM 22 and LLVM 23 output differ:\n%s", tc.name, diff)
		}
	}

	// A GEP over a type of a different size must still differ.
	if Diff(wasm+"  %0 = getelementptr inbounds i64, ptr %p, i32 %i\n", wasm+"  %0 = getelementptr inbounds [4 x i8], ptr %p, i32 %i\n") == "" {
		t.Error("GEP over i64 compared equal to a GEP over [4 x i8]")
	}
	// A changed attribute group must still differ.
	if Diff("  call void @f() #1\nattributes #1 = { nounwind }\n", "  call void @f() #1\nattributes #1 = { nounwind willreturn }\n") == "" {
		t.Error("different attribute groups compared equal")
	}
	// The compiler sets nuw on mul, so a changed mul flag must still differ.
	if Diff("  %s = mul nuw i32 %a, %b\n", "  %s = mul i32 %a, %b\n") == "" {
		t.Error("mul with and without nuw compared equal")
	}
}

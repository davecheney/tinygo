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

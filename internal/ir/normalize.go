// Package ir compares LLVM IR text in tests across LLVM versions.
package ir

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/tinygo-org/tinygo/internal/diff"
	"tinygo.org/x/go-llvm"
)

// GoldenLLVMVersion is the LLVM major version that writes golden files.
const GoldenLLVMVersion = 22

// WriteGolden writes s unchanged to the golden file at path. It fails unless
// the LLVM in use is GoldenLLVMVersion, so golden files hold only its output.
func WriteGolden(path, s string) error {
	if llvm.VersionMajor != GoldenLLVMVersion {
		return fmt.Errorf("golden files must be written with LLVM %d, not LLVM %s", GoldenLLVMVersion, llvm.Version)
	}
	return os.WriteFile(path, []byte(s), 0666)
}

// Normalize canonicalizes LLVM-version-specific IR spellings, so that output
// from any supported LLVM version can be compared with the golden files.
func Normalize(s string) string {
	// LLVM 21+ prints 'captures(none)' after co-occurring attributes such as
	// 'readonly' (e.g. "ptr readonly captures(none)"), where older LLVM
	// printed 'nocapture' first (e.g. "ptr nocapture readonly"). Normalize
	// both sides to the new spelling so the comparison works on either.
	s = normalizeCapturesAttr(s)

	// LLVM 21+ also added an explicit 'nocreateundeforpoison' attribute to
	// certain intrinsic declarations (e.g. llvm.umin) that were implicitly
	// assumed not to create undef/poison before. It's unrelated to the
	// behavior under test, so ignore it for comparison.
	s = strings.ReplaceAll(s, "nocreateundeforpoison ", "")

	// LLVM 22 dropped the (redundant) i64 size argument from
	// llvm.lifetime.start/end. Normalize away that argument so output from
	// older LLVM matches the golden files.
	s = lifetimeSizeArgRe.ReplaceAllString(s, "$1")

	// LLVM 22 renamed the wasm32-unknown-wasi triple to wasm32-unknown-wasip1.
	s = strings.ReplaceAll(s, `target triple = "wasm32-unknown-wasi"`, `target triple = "wasm32-unknown-wasip1"`)

	// LLVM 23 prints infinities and NaNs as +inf, +qnan, +nan(0x1) or
	// +snan(0x1). Older LLVM printed their bits in hex.
	s = fpSpecialRe.ReplaceAllStringFunc(s, fpSpecialToHex)

	// LLVM 23 prints a float that has no short decimal form as its own bits,
	// for example f0x4F800000. Older LLVM printed the bits of the equal double.
	s = floatBitsRe.ReplaceAllStringFunc(s, floatBitsToHex)

	// LLVM 23 instcombine rewrites the source element type of a GEP with one
	// index to an i8 array of the same size. Do the same on both sides.
	s = normalizeGEPTypes(s)

	// TinyGo does not set nuw or nsw on add or sub. instcombine infers these
	// flags, and LLVM 23 infers them in more places than LLVM 22.
	s = addSubFlagsRe.ReplaceAllString(s, "= $1 ")

	// The numbers of the attribute groups change when LLVM adds or removes an
	// attribute. Compare the contents of the groups and not their numbers. This
	// runs last, so that the groups contain the normalized attributes.
	s = resolveAttributeGroups(s)

	return s
}

// Diff compares two LLVM IR strings, ignoring irrelevant lines (comments,
// empty lines, etc.) and normalizing LLVM-version-specific spellings via
// Normalize. It returns "" when they are equal, otherwise a unified diff.
func Diff(expected, actual string) string {
	exp := strings.Join(filterIrrelevantLines(strings.Split(Normalize(expected), "\n")), "\n") + "\n"
	act := strings.Join(filterIrrelevantLines(strings.Split(Normalize(actual), "\n")), "\n") + "\n"
	return string(diff.Diff("expected", []byte(exp), "actual", []byte(act)))
}

// nocaptureAttrRe matches the pre-LLVM21 'nocapture' attribute directly
// followed by a co-occurring attribute. LLVM 21+ prints 'captures(none)' after
// such an attribute instead.
var nocaptureAttrRe = regexp.MustCompile(`(\s)nocapture\s+(readonly|readnone|writeonly|nonnull)\b`)

// nocaptureRe matches any other pre-LLVM21 'nocapture' attribute.
var nocaptureRe = regexp.MustCompile(`(\s)nocapture\b`)

// lifetimeSizeArgRe matches the i64 size argument of an
// llvm.lifetime.start/end call or declaration, which LLVM 22 removed.
var lifetimeSizeArgRe = regexp.MustCompile(`(@llvm\.lifetime\.(?:start|end)\.p0\()i64(?: immarg| \d+), `)

// nosyncAttrRe matches the standalone 'nosync' function attribute, which
// LLVM 23 started inferring for llvm.memcpy/llvm.memmove declarations.
var nosyncAttrRe = regexp.MustCompile(`\bnosync\s+`)

// guidAttachmentRe matches the inline '!guid !N' metadata LLVM 23 attaches
// to every GlobalValue once a pass builds a module summary. A global's
// attachment is comma separated, a function's is space separated.
var guidAttachmentRe = regexp.MustCompile(`,?\s*!guid\s+!\d+`)

// guidMetadataRe matches the standalone metadata node backing a '!guid'
// attachment.
var guidMetadataRe = regexp.MustCompile(`(?m)^!\d+ = !\{i64 -?\d+\}\n?`)

// targetMemAttrRe matches the target_mem entries of a memory() attribute.
// Older LLVM numbered them target_mem0/target_mem1; LLVM 23 emits one
// unnumbered target_mem instead.
var targetMemAttrRe = regexp.MustCompile(`(,\s*target_mem\d*: none)+`)

// nofreeCapturesNoneRe matches LLVM 23's added 'nofree' on a parameter that's
// already 'captures(none)'.
var nofreeCapturesNoneRe = regexp.MustCompile(`\bnofree\s+((?:(?:readonly|readnone|writeonly|nonnull)\s+)?captures\(none\))`)

// fpSpecialRe matches an LLVM 23 infinity or NaN constant after its type.
// The payload of nan() and snan() is in the mantissa bits of that type,
// below the quiet bit. A constant without a type in front, such as the second
// operand of fadd, is not matched.
var fpSpecialRe = regexp.MustCompile(`\b(half|bfloat|float|double) ([+-])(inf|qnan|nan\(0x[0-9A-Fa-f]+\)|snan\(0x[0-9A-Fa-f]+\))`)

// fpSpecialToHex rewrites a match of fpSpecialRe to the hex spelling of LLVM
// 22. LLVM 22 printed half and bfloat as their bits (0xH, 0xR), and float and
// double as the bits of the equal double value.
func fpSpecialToHex(match string) string {
	m := fpSpecialRe.FindStringSubmatch(match)
	typ, negative, value := m[1], m[2] == "-", m[3]

	mantissaBits := map[string]uint{"half": 10, "bfloat": 7, "float": 23, "double": 52}[typ]
	quietBit := uint64(1) << (mantissaBits - 1)
	var mantissa uint64
	switch {
	case value == "inf":
	case value == "qnan":
		mantissa = quietBit
	case strings.HasPrefix(value, "nan("):
		mantissa = quietBit | parsePayload(value)
	default: // snan(0x...)
		mantissa = parsePayload(value)
	}

	var sign uint64
	if negative {
		sign = 1
	}
	switch typ {
	case "half":
		return fmt.Sprintf("%s 0xH%04X", typ, sign<<15|0x1f<<10|mantissa)
	case "bfloat":
		return fmt.Sprintf("%s 0xR%04X", typ, sign<<15|0xff<<7|mantissa)
	case "float":
		// A float NaN keeps its payload when it widens to double.
		mantissa <<= 52 - 23
	}
	return fmt.Sprintf("%s 0x%016X", typ, sign<<63|0x7ff<<52|mantissa)
}

// parsePayload returns the hex payload inside "nan(0x...)" or "snan(0x...)".
func parsePayload(value string) uint64 {
	hex := value[strings.Index(value, "0x")+2 : len(value)-1]
	payload, _ := strconv.ParseUint(hex, 16, 64)
	return payload
}

// normalizeCapturesAttr rewrites the pre-LLVM21 'nocapture' attribute to the
// LLVM 21+ 'captures(none)' spelling, and drops LLVM 23's added
// 'nosync' attribute and '!guid' metadata, so golden files keep matching
// across versions.
func normalizeCapturesAttr(s string) string {
	s = nocaptureAttrRe.ReplaceAllString(s, "${1}${2} captures(none)")
	s = nocaptureRe.ReplaceAllString(s, "${1}captures(none)")
	s = nosyncAttrRe.ReplaceAllString(s, "")
	s = guidAttachmentRe.ReplaceAllString(s, "")
	s = guidMetadataRe.ReplaceAllString(s, "")
	s = targetMemAttrRe.ReplaceAllString(s, "")
	s = nofreeCapturesNoneRe.ReplaceAllString(s, "$1")
	return s
}

// filterIrrelevantLines removes lines from the input slice of strings that
// are not relevant in comparing IR. For example, empty lines and comments are
// stripped out.
func filterIrrelevantLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		line = strings.Split(line, ";")[0]  // strip out comments/info
		line = strings.TrimRight(line, " ") // remove trailing spaces from comments
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "source_filename = ") {
			continue
		}
		if strings.HasPrefix(line, "@tinygo.indirect-abi = ") {
			continue
		}
		out = append(out, line)
	}
	return out
}

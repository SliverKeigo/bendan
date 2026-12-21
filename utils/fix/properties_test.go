package fix

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// Historical fix 440bb9f + Invariant I4:
// - Imports(code) is 100% deterministic across repeated invocations (repros TestFix flake on HEAD).
// - Already-imported packages (by path basename or explicit alias) are never re-imported.
// - Never emits duplicate import directives.
// - Unknown symbols on colliding basenames (rand/template/scanner/pprof) never emit bogus imports.
func TestPropertyFix440bb9fAndInvariantI4DeterminismAndSoundness(t *testing.T) {
	// Explicit I4 counterexamples that failed on HEAD 4ee97f0:
	for _, bogus := range []string{
		`package main; func main() { rand.NotARealSymbol() }`,
		`package main; func main() { template.NotARealSymbol() }`,
		`package main; func main() { scanner.NotARealSymbol() }`,
		`package main; func main() { pprof.NotARealSymbol() }`,
	} {
		if got := Imports(bogus); got != "" {
			t.Fatalf("I4 violated: Imports(%q) = %q, want empty for unknown colliding symbol", bogus, got)
		}
	}

	// Colliding disambiguation cases must be deterministic across 50 runs:
	collidingCases := []struct {
		code string
		want string
	}{
		{`package main; func main() { rand.Seed(1); fmt.Println(1) }`, `import"math/rand";import"fmt";`},
		{`package main; func main() { _, _ = rand.Prime(rand.Reader, 16) }`, `import"crypto/rand";`},
		{`package main; func main() { _ = template.HTMLEscapeString("<a>") }`, `import"text/template";`},
		{`package main; func main() { var _ template.HTML }`, `import"html/template";`},
		{`package main; func main() { var _ scanner.Scanner; _ = scanner.ScanIdents }`, `import"text/scanner";`},
		{`package main; func main() { _ = pprof.Index }`, `import"net/http/pprof";`},
		{`package main; func main() { _ = pprof.StartCPUProfile(nil) }`, `import"runtime/pprof";`},
	}
	for _, tc := range collidingCases {
		for i := 0; i < 50; i++ {
			if got := Imports(tc.code); got != tc.want {
				t.Fatalf("run %d: Imports(%q) = %q, want %q", i, tc.code, got, tc.want)
			}
		}
	}

	// Randomized property test over 200 generated Go snippets:
	type stmt struct {
		pkg      string
		impPath  string
		callCode string
	}
	pool := []stmt{
		{"fmt", "fmt", `fmt.Println("hi")`},
		{"strings", "strings", `_ = strings.ToUpper("a")`},
		{"strconv", "strconv", `_ = strconv.Itoa(1)`},
		{"time", "time", `_ = time.Now()`},
		{"json", "encoding/json", `_, _ = json.Marshal(1)`},
		{"rand", "math/rand", `rand.Seed(1)`},
		{"math", "math", `_ = math.Abs(-1)`},
		{"bytes", "bytes", `var _ bytes.Buffer`},
	}

	rng := rand.New(rand.NewPCG(301, 302))
	for trial := 0; trial < 200; trial++ {
		perm := rng.Perm(len(pool))
		count := rng.IntN(len(pool)-1) + 2
		chosen := perm[:count]

		var b strings.Builder
		b.WriteString("package main\n")
		imported := make(map[string]bool)
		for _, idx := range chosen {
			if rng.IntN(3) == 0 {
				s := pool[idx]
				imported[s.pkg] = true
				if rng.IntN(2) == 0 {
					b.WriteString(`import "` + s.impPath + "\"\n")
				} else {
					b.WriteString(`import ` + s.pkg + ` "` + s.impPath + "\"\n")
				}
			}
		}
		b.WriteString("func main() {\n")
		for _, idx := range chosen {
			b.WriteString("\t" + pool[idx].callCode + "\n")
		}
		b.WriteString("}\n")
		code := b.String()

		first := Imports(code)
		// Determinism across 15 repeated calls:
		for rep := 0; rep < 15; rep++ {
			if got := Imports(code); got != first {
				t.Fatalf("trial %d rep %d: nondeterministic Imports: %q vs %q", trial, rep, got, first)
			}
		}
		// Never re-import already imported packages (fix 440bb9f):
		for _, idx := range chosen {
			s := pool[idx]
			directive := `import"` + s.impPath + `";`
			if imported[s.pkg] && strings.Contains(first, directive) {
				t.Fatalf("trial %d: re-imported already imported %q in %q", trial, s.impPath, first)
			}
			if !imported[s.pkg] && !strings.Contains(first, directive) {
				t.Fatalf("trial %d: missed missing import %q in %q", trial, s.impPath, first)
			}
			// No duplicate imports:
			if strings.Count(first, directive) > 1 {
				t.Fatalf("trial %d: duplicate import %q in %q", trial, s.impPath, first)
			}
		}
	}
}

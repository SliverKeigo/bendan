package eval

import (
	"go/parser"
	"go/token"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

// Historical fix 4a7fea0:
// Node.compile wraps single-line pure expressions (even when strings contain ";" or
// "console.log()") with the nonce wrapper, while leaving multi-line snippets,
// control-flow statements, declarations, console.* calls, and semicolon-separated
// statements unwrapped.
func TestPropertyFix4a7fea0NodeCompile(t *testing.T) {
	n := NewNode()
	rng := rand.New(rand.NewPCG(401, 402))

	pureExprs := []string{
		"1 + 2",
		"'hello;world'",
		`"console.log()"`,
		"`if (1) {}`",
		"[1, 2, 3].map(x => x * 2)",
		"Math.max(1, 2)",
		"'foo\\n' + console.log('bar')",
	}
	nonExprs := []string{
		"console.log('hi')",
		"console.error(123)",
		"if (1) console.log('ok')",
		"for (let i = 0; i < 3; i++) console.log(i)",
		"while (false) {}",
		"const x = 1",
		"let y = 2",
		"var z = 3",
		"function f() { return 1 }",
		"try { 1 } catch (e) {}",
		"a = 1; b = 2",
		"1 + 1\n2 + 2",
	}

	for trial := 0; trial < 200; trial++ {
		nonce := "nonce" + strconv.Itoa(trial)

		expr := pureExprs[rng.IntN(len(pureExprs))]
		compiled := n.compile(expr, nonce)
		wantPrefix := "console.log('" + nonce + "');console.log('" + nonce + "',"
		if !strings.HasPrefix(compiled, wantPrefix) || !strings.HasSuffix(compiled, ");") {
			t.Fatalf("trial %d: pure expr %q was not wrapped with nonce: %q", trial, expr, compiled)
		}

		stmt := nonExprs[rng.IntN(len(nonExprs))]
		if got := n.compile(stmt, nonce); got != stmt {
			t.Fatalf("trial %d: non-expr %q was unexpectedly modified: %q", trial, stmt, got)
		}
	}
}

// Property: Go.compile always produces syntactically valid Go with package main
// and a func main() entry point for arbitrary valid expressions, statements, and programs.
func TestPropertyGoCompileProducesValidGoAST(t *testing.T) {
	g := NewGo()
	rng := rand.New(rand.NewPCG(501, 502))

	snippets := []string{
		"1 + 1",
		`strings.ToUpper("abc")`,
		`fmt.Println("hello")`,
		`x := strconv.Itoa(42); fmt.Print(x)`,
		"func add(a, b int) int { return a + b }\nfunc main() { fmt.Print(add(1, 2)) }",
		"package main\nfunc main() { fmt.Println(time.Second) }",
		"// comment\n1 + 2",
	}

	for trial := 0; trial < 200; trial++ {
		code := snippets[rng.IntN(len(snippets))]
		compiled := g.compile(code)
		f, err := parser.ParseFile(token.NewFileSet(), "", compiled, 0)
		if err != nil {
			t.Fatalf("trial %d: Go.compile(%q) produced invalid Go:\n%s\nerr: %v", trial, code, compiled, err)
		}
		if f.Name.Name != "main" {
			t.Fatalf("trial %d: package name = %q, want main", trial, f.Name.Name)
		}
		if !strings.Contains(compiled, "func main(") {
			t.Fatalf("trial %d: compiled output missing func main: %s", trial, compiled)
		}
	}

	// Regression for I16: syntactically broken Go must not be duplicated by fix.Imports splicing.
	broken := g.compile("func (")
	if strings.Count(broken, "package main") != 1 {
		t.Fatalf("I16 violated: broken input duplicated package main: %q", broken)
	}
}

// Invariant I8: shared HTTP client enforces a finite timeout.
func TestInvariantI8HTTPClientTimeout(t *testing.T) {
	if evalHTTPClient == nil || evalHTTPClient.Timeout <= 0 {
		t.Fatalf("I8 violated: evalHTTPClient must have a positive Timeout, got %#v", evalHTTPClient)
	}
}

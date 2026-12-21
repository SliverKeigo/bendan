package fix

import "testing"

func BenchmarkImports(b *testing.B) {
	code := `package main
func main() {
	rand.Seed(33)
	fmt.Println(strings.ToUpper(strconv.Itoa(rand.Intn(10))), time.Now(), json.Marshal(nil))
}`
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Imports(code)
	}
}

func BenchmarkMatch(b *testing.B) {
	right := map[string]bool{"Println": true, "Sprintf": true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = match("fmt", right)
	}
}

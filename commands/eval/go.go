package eval

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/sxyazi/bendan/utils/fix"
)

const evalUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/105.0.0.0 Safari/537.36 Edg/105.0.1321.0"

var evalHTTPClient = &http.Client{Timeout: 15 * time.Second}

type Go struct{}

type goResult struct {
	Errors string
	Events []struct {
		Delay   int
		Kind    string
		Message string
	}
}

var reGoFnEntry = regexp.MustCompile(`func\s+main\s*\(\s*\)\s*{(?:\s|\b)`)
var reGoPackEntry = regexp.MustCompile(`(?m)package[ \t]+main[ \t]*(?:;|\r?\n|$)`)
var reGoComment = regexp.MustCompile(`(?m)^\s*//.*$`)

func (*Go) compile(code string) string {
	// Check if the code is an expression
	noComment := strings.TrimSpace(reGoComment.ReplaceAllString(code, ""))
	if _, err := parser.ParseExpr(code); err != nil {
		// fallthrough
	} else if !strings.HasPrefix(noComment, "fmt.") {
		code = `fmt.Print(` + code + `)`
	}

	// Add package main if not present
	var buf bytes.Buffer
	if !reGoPackEntry.MatchString(noComment) {
		buf.WriteString(`package main;`)
	}

	if reGoFnEntry.MatchString(noComment) {
		buf.WriteString(strings.TrimSpace(code))
	} else {
		buf.WriteString(`func main(){ `)
		buf.WriteString(code)
		buf.WriteString(` }`)
	}

	// Add imports for all the packages used
	src := buf.String()
	if s := fix.Imports(src); s != "" {
		if loc := reGoPackEntry.FindStringIndex(src); loc != nil {
			sep := ""
			if last := src[loc[1]-1]; last != ';' && last != '\n' {
				sep = ";"
			}
			return src[:loc[1]] + sep + s + src[loc[1]:]
		}
	}
	return src
}

func (g *Go) Eval(code string) []string {
	data := url.Values{
		"version": {"2"},
		"withVet": {"true"},
		"body":    {g.compile(code)},
	}

	// Set up the request
	req, err := http.NewRequest(http.MethodPost, "https://go.dev/_/compile", strings.NewReader(data.Encode()))
	if err != nil {
		return []string{"Error: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", evalUserAgent)

	resp, err := evalHTTPClient.Do(req)
	if err != nil {
		return []string{"Error: " + err.Error()}
	}
	defer resp.Body.Close()

	// Read the response
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return []string{"Error: " + err.Error()}
	}

	// Parse the response
	var result goResult
	if err = json.Unmarshal(b, &result); err != nil {
		return []string{"Error: " + err.Error()}
	}

	// Check for errors
	if result.Errors != "" {
		if strings.Contains(result.Errors, " (no value) used as value") {
			return nil
		}
		return []string{result.Errors}
	}

	output := make([]string, 0, len(result.Events))
	for _, event := range result.Events {
		switch event.Kind {
		case "stdout", "stderr":
			fallthrough
		default:
			output = append(output, event.Message)
		}
	}
	return output
}

func NewGo() *Go {
	return &Go{}
}

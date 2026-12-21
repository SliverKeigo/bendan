package commands

import (
	"bytes"
	"context"
	"regexp"
	"strings"

	"github.com/sxyazi/bendan/commands/eval"
	"github.com/sxyazi/bendan/platform"
)

var reEval = regexp.MustCompile(`(?mi)^//\s*(go|golang|js|javascript|node|nodejs)[\s\n]+([\s\S]+)`)

// Eval executes Go or JavaScript after a double-slash command.
func Eval(ctx context.Context, message *platform.Message) bool {
	if !strings.Contains(message.Text, "//") {
		return false
	}
	matches := reEval.FindStringSubmatch(message.Text)
	if len(matches) < 3 {
		return false
	}
	if !isAdministrator(message) {
		return true
	}

	var lines []string
	switch strings.ToLower(matches[1]) {
	case "go", "golang":
		lines = eval.NewGo().Eval(matches[2])
	case "js", "javascript", "node", "nodejs":
		lines = eval.NewNode().Eval(matches[2])
	default:
		lines = []string{"Unknown language"}
	}

	var output bytes.Buffer
	for _, line := range lines {
		output.WriteString(line)
	}
	if output.Len() == 0 {
		output.WriteString("No output")
	}
	replyText(ctx, message, output.String())
	return true
}

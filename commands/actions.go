package commands

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sxyazi/bendan/utils"
)

//go:embed actions.default.json
var defaultActionData []byte

const defaultActionLexiconPath = "actions.json"

type actionLexicon struct {
	Chinese map[string]string `json:"zh"`
	Latin   map[string]string `json:"latin"`
}

type actionSnapshot struct {
	lexicon actionLexicon
	path    string
	updated time.Time
}

var (
	actionCurrent atomic.Pointer[actionSnapshot]
	actionWriteMu sync.Mutex
)

func init() {
	if err := LoadActionLexicon(actionLexiconPath()); err != nil {
		panic(fmt.Sprintf("load action lexicon: %v", err))
	}
}

func actionLexiconPath() string {
	if path := utils.Config("action_lexicon_path"); path != "" {
		return path
	}
	return defaultActionLexiconPath
}

// LoadActionLexicon loads a JSON lexicon from path, falling back to the embedded defaults when absent.
func LoadActionLexicon(path string) error {
	lexicon, err := readActionLexicon(path)
	if err != nil {
		return err
	}
	actionCurrent.Store(&actionSnapshot{
		lexicon: lexicon,
		path:    path,
		updated: time.Now(),
	})
	return nil
}

func readActionLexicon(path string) (actionLexicon, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return actionLexicon{}, fmt.Errorf("read %s: %w", path, err)
		}
		data = defaultActionData
	}

	var lexicon actionLexicon
	if err := json.Unmarshal(data, &lexicon); err != nil {
		return actionLexicon{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := lexicon.validate(); err != nil {
		return actionLexicon{}, err
	}
	return lexicon, nil
}

func WatchActionLexicon(ctx context.Context, interval time.Duration) {
	path, _, _, _ := actionLexiconStatus()
	var lastStatMtime time.Time
	var lastStatSize int64
	if info, err := os.Stat(path); err == nil {
		lastStatMtime = info.ModTime()
		lastStatSize = info.Size()
	}
	lastFingerprint := actionLexiconFingerprint(path)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			// Fast-path skip when file size and mtime haven't changed and mtime is not in the current second.
			if info.Size() == lastStatSize && info.ModTime().Equal(lastStatMtime) && time.Since(lastStatMtime) > time.Second {
				continue
			}
			lastStatSize = info.Size()
			lastStatMtime = info.ModTime()

			fingerprint := actionLexiconFingerprint(path)
			if fingerprint == "" || fingerprint == lastFingerprint {
				continue
			}
			if err := LoadActionLexicon(path); err != nil {
				log.Printf("action lexicon reload failed path=%q error=%v; keeping previous lexicon", path, err)
				lastFingerprint = fingerprint
				continue
			}
			lastFingerprint = fingerprint
			zh, latin := actionLexiconCounts()
			log.Printf("action lexicon reloaded path=%q zh=%d latin=%d", path, zh, latin)
		}
	}
}

func actionLexiconFingerprint(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return string(sum[:])
}

func actionLexiconCounts() (zh, latin int) {
	snap := actionCurrent.Load()
	return len(snap.lexicon.Chinese), len(snap.lexicon.Latin)
}

func actionLexiconSnapshot() actionLexicon {
	return actionCurrent.Load().lexicon
}

func ActionLexiconStatus() (path string, updated time.Time, zh, latin int) {
	return actionLexiconStatus()
}

func actionLexiconStatus() (path string, updated time.Time, zh, latin int) {
	snap := actionCurrent.Load()
	return snap.path, snap.updated, len(snap.lexicon.Chinese), len(snap.lexicon.Latin)
}

func (lexicon actionLexicon) validate() error {
	if len(lexicon.Chinese) == 0 && len(lexicon.Latin) == 0 {
		return fmt.Errorf("action lexicon must define zh or latin actions")
	}
	for action, display := range lexicon.Chinese {
		if strings.TrimSpace(action) == "" || strings.TrimSpace(display) == "" {
			return fmt.Errorf("zh action and display must not be empty")
		}
	}
	for action, display := range lexicon.Latin {
		if strings.TrimSpace(action) == "" || strings.TrimSpace(display) == "" {
			return fmt.Errorf("latin action and display must not be empty")
		}
	}
	return nil
}

func lowerIfUpperASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
		if s[i] >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
	}
	return s
}

func isAction(action string) bool {
	if action == "" {
		return false
	}
	lexicon := actionLexiconSnapshot()
	if _, ok := lexicon.Chinese[action]; ok {
		return true
	}
	if strings.HasSuffix(action, "了") {
		_, ok := lexicon.Chinese[strings.TrimSuffix(action, "了")]
		return ok
	}
	_, ok := lexicon.Latin[lowerIfUpperASCII(action)]
	return ok
}

func isSlashAction(action string) bool {
	if isAction(action) {
		return true
	}
	r, size := utf8.DecodeRuneInString(action)
	return size > 0 && !unicode.IsLetter(r) && !unicode.IsNumber(r)
}

func actionDisplay(action string) string {
	lexicon := actionLexiconSnapshot()
	if display, ok := lexicon.Chinese[action]; ok {
		return display
	}
	if strings.HasSuffix(action, "了") {
		if _, ok := lexicon.Chinese[strings.TrimSuffix(action, "了")]; ok {
			return action
		}
	}
	if display, ok := lexicon.Latin[lowerIfUpperASCII(action)]; ok {
		return display
	}
	return action
}

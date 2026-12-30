package learning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxyazi/bendan/platform"
)

const (
	// MaxMediaBytes limits downloaded sticker file size (2 MiB accommodates animated GIF memes).
	MaxMediaBytes = 2 << 20 // 2 MiB
	// maxStaticStickerDim rejects misclassified large desktop screenshots/photos while permitting memes.
	maxStaticStickerDim = 1200
	mediaTimeout        = 10 * time.Second
)

// MediaStore caches learned QQ custom memes/images in a local mounted volume
// directory deduplicated by SHA-256 content hash.
type MediaStore struct {
	dir    string
	client *http.Client

	mu         sync.RWMutex
	uniqueMap  map[string]string   // OneBot file_unique -> cached mediaID
	knownFiles map[string]struct{} // validated cached mediaIDs confirmed on disk
}

// NewMediaStore creates the mounted media directory if absent and initializes MediaStore.
func NewMediaStore(dir string) (*MediaStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("media directory is empty")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create media directory %s: %w", dir, err)
	}
	return &MediaStore{
		dir:        dir,
		client:     &http.Client{Timeout: mediaTimeout},
		uniqueMap:  make(map[string]string),
		knownFiles: make(map[string]struct{}),
	}, nil
}

// Dir returns the storage directory path.
func (m *MediaStore) Dir() string {
	if m == nil {
		return ""
	}
	return m.dir
}

// SetHTTPClient overrides the HTTP client used to download images (useful in tests).
func (m *MediaStore) SetHTTPClient(client *http.Client) {
	if m != nil && client != nil {
		m.client = client
	}
}

// IsValidMediaID validates canonical cached meme filenames (<24 lowercase hex>.<ext>)
// to prevent any path traversal.
func IsValidMediaID(id string) bool {
	dot := strings.IndexByte(id, '.')
	if dot != 24 {
		return false
	}
	hexPart := id[:24]
	for i := 0; i < len(hexPart); i++ {
		c := hexPart[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	switch id[25:] {
	case "jpg", "png", "gif", "webp":
		return true
	default:
		return false
	}
}

func extAndMimeForBytes(data []byte) (ext, mimeType string, ok bool) {
	mimeType = http.DetectContentType(data)
	switch mimeType {
	case "image/jpeg":
		return "jpg", mimeType, true
	case "image/png":
		return "png", mimeType, true
	case "image/gif":
		return "gif", mimeType, true
	case "image/webp":
		return "webp", mimeType, true
	default:
		return "", "", false
	}
}

func mimeForMediaID(id string) string {
	switch {
	case strings.HasSuffix(id, ".jpg"):
		return "image/jpeg"
	case strings.HasSuffix(id, ".png"):
		return "image/png"
	case strings.HasSuffix(id, ".gif"):
		return "image/gif"
	case strings.HasSuffix(id, ".webp"):
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

// SaveBytes deduplicates raw image bytes by SHA-256 and persists them atomically.
func (m *MediaStore) SaveBytes(data []byte, fileUnique string) (string, error) {
	if m == nil {
		return "", errors.New("media store is nil")
	}
	if len(data) == 0 || len(data) > MaxMediaBytes {
		return "", fmt.Errorf("image size %d out of bounds", len(data))
	}
	ext, _, ok := extAndMimeForBytes(data)
	if !ok {
		return "", errors.New("unsupported image content type")
	}
	if ext != "gif" {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			if cfg.Width > maxStaticStickerDim || cfg.Height > maxStaticStickerDim {
				return "", fmt.Errorf("image dimensions %dx%d exceed sticker limit %d", cfg.Width, cfg.Height, maxStaticStickerDim)
			}
		}
	}
	sum := sha256.Sum256(data)
	mediaID := hex.EncodeToString(sum[:12]) + "." + ext
	target := filepath.Join(m.dir, mediaID)

	if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
		tmp, err := os.CreateTemp(m.dir, ".meme-*.tmp")
		if err != nil {
			return "", err
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			_ = os.Remove(tmpName)
			return "", err
		}
		if err := tmp.Chmod(0644); err != nil {
			tmp.Close()
			_ = os.Remove(tmpName)
			return "", err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return "", err
		}
		if err := os.Rename(tmpName, target); err != nil {
			_ = os.Remove(tmpName)
			// Another goroutine may have written the same hash concurrently.
			if _, statErr := os.Stat(target); statErr != nil {
				return "", err
			}
		}
	}

	m.mu.Lock()
	if m.knownFiles == nil {
		m.knownFiles = make(map[string]struct{})
	}
	m.knownFiles[mediaID] = struct{}{}
	if fileUnique != "" {
		if len(m.uniqueMap) > 4096 {
			m.uniqueMap = make(map[string]string)
		}
		m.uniqueMap[fileUnique] = mediaID
	}
	m.mu.Unlock()
	return mediaID, nil
}

// CacheImage downloads an image from rawURL (http/https only) and caches it locally.
// If fileUnique was seen before and the cached file still exists on disk, skips network I/O.
func (m *MediaStore) CacheImage(ctx context.Context, rawURL, fileUnique string) (string, error) {
	if m == nil {
		return "", errors.New("media store is nil")
	}
	if fileUnique != "" {
		m.mu.RLock()
		cached, ok := m.uniqueMap[fileUnique]
		m.mu.RUnlock()
		if ok && IsValidMediaID(cached) {
			if _, err := os.Stat(filepath.Join(m.dir, cached)); err == nil {
				return cached, nil
			}
		}
	}

	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid image URL %q", rawURL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download image status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxMediaBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > MaxMediaBytes {
		return "", errors.New("image exceeds maximum size limit")
	}
	return m.SaveBytes(data, fileUnique)
}

// HasMedia reports whether mediaID exists in the local cache using an in-memory
// existence cache with os.Stat fallback, avoiding reading or base64-encoding files.
func (m *MediaStore) HasMedia(mediaID string) bool {
	if m == nil || !IsValidMediaID(mediaID) {
		return false
	}
	m.mu.RLock()
	_, ok := m.knownFiles[mediaID]
	m.mu.RUnlock()
	if ok {
		return true
	}
	if _, err := os.Stat(filepath.Join(m.dir, mediaID)); err != nil {
		return false
	}
	m.mu.Lock()
	if m.knownFiles == nil {
		m.knownFiles = make(map[string]struct{})
	}
	m.knownFiles[mediaID] = struct{}{}
	m.mu.Unlock()
	return true
}

// LoadMedia reads a validated cached meme file and returns its bytes and MIME type.
func (m *MediaStore) LoadMedia(mediaID string) ([]byte, string, error) {
	if m == nil {
		return nil, "", errors.New("media store is nil")
	}
	if !IsValidMediaID(mediaID) {
		return nil, "", fmt.Errorf("invalid media id %q", mediaID)
	}
	data, err := os.ReadFile(filepath.Join(m.dir, mediaID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			m.mu.Lock()
			delete(m.knownFiles, mediaID)
			m.mu.Unlock()
		}
		return nil, "", err
	}
	return data, mimeForMediaID(mediaID), nil
}

// EncodeImageForAI returns base64 image bytes suitable for OCR and vision models.
// Animated GIFs are converted to a single static PNG frame for model compatibility.
func EncodeImageForAI(data []byte, mediaID string) string {
	if strings.HasSuffix(mediaID, ".gif") {
		if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err == nil {
				return base64.StdEncoding.EncodeToString(buf.Bytes())
			}
		}
	}
	return base64.StdEncoding.EncodeToString(data)
}

// Count returns the number of cached meme files in the media directory.
func (m *MediaStore) Count() int {
	return len(m.ListMediaIDs())
}

// ListMediaIDs returns all valid cached meme filenames currently on disk.
func (m *MediaStore) ListMediaIDs() []string {
	if m == nil {
		return nil
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && IsValidMediaID(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// stripMentionText removes whitespace-bounded @mention / @@mention tokens that
// QQ/NapCat sometimes embeds in text segments, while preserving mid-word '@'
// characters such as email addresses.
func stripMentionText(s string) string {
	if !strings.ContainsRune(s, '@') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	i := 0
	atBoundary := true
	for i < len(s) {
		b := s[i]
		if atBoundary && b == '@' {
			// Skip until next ASCII/Unicode whitespace.
			for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
				i++
			}
			// Skip trailing horizontal spaces immediately following the mention token.
			for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			atBoundary = true
			continue
		}
		out.WriteByte(b)
		atBoundary = b == ' ' || b == '\t' || b == '\n' || b == '\r'
		i++
	}
	return strings.TrimSpace(out.String())
}

// BuildCanonical converts a platform.Message into a stable canonical representation
// (mixing plain text, [face:<id>], and locally-cached [meme:<hash>.<ext>]), along
// with plainText and whether the message is pure text.
func BuildCanonical(ctx context.Context, msg *platform.Message, media *MediaStore) (canonical, plainText string, isPureText bool, ok bool) {
	if msg == nil || msg.HasUnsupportedMedia {
		return "", "", false, false
	}

	if len(msg.Segments) == 0 {
		text := stripMentionText(strings.TrimSpace(msg.Text))
		if text == "" {
			return "", "", false, false
		}
		return text, text, true, true
	}

	var canonBuf strings.Builder
	var plainBuf strings.Builder
	hasMedia := false
	for _, seg := range msg.Segments {
		switch seg.Kind {
		case "text":
			cleaned := stripMentionText(seg.Text)
			if cleaned != "" {
				if canonBuf.Len() > 0 && !strings.HasSuffix(canonBuf.String(), " ") && !strings.HasSuffix(canonBuf.String(), "]") {
					canonBuf.WriteByte(' ')
				}
				if plainBuf.Len() > 0 && !strings.HasSuffix(plainBuf.String(), " ") {
					plainBuf.WriteByte(' ')
				}
				canonBuf.WriteString(cleaned)
				plainBuf.WriteString(cleaned)
			}
		case "face":
			if seg.FaceID == "" || !isDigits(seg.FaceID) {
				continue
			}
			hasMedia = true
			canonBuf.WriteString("[face:")
			canonBuf.WriteString(seg.FaceID)
			canonBuf.WriteByte(']')
		case "image":
			// Only cache and learn actual QQ memes/stickers, skipping ordinary photos & screenshots.
			if !seg.IsSticker || media == nil || seg.URL == "" {
				return "", "", false, false
			}
			mediaID, err := media.CacheImage(ctx, seg.URL, seg.FileUnique)
			if err != nil {
				return "", "", false, false
			}
			hasMedia = true
			canonBuf.WriteString("[meme:")
			canonBuf.WriteString(mediaID)
			canonBuf.WriteByte(']')
		}
	}

	canonical = strings.TrimSpace(canonBuf.String())
	plainText = strings.TrimSpace(plainBuf.String())
	if canonical == "" {
		return "", "", false, false
	}
	return canonical, plainText, !hasMedia, true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// HasMediaTokens reports whether a canonical string embeds [meme:...] or [face:...] tokens.
func HasMediaTokens(canonical string) bool {
	return strings.Contains(canonical, "[meme:") || strings.Contains(canonical, "[face:")
}

// CanSendCanonical verifies that every [meme:...] token referenced in canonical
// exists in media without reading file bytes or allocating base64 buffers.
func CanSendCanonical(canonical string, media *MediaStore) bool {
	if canonical == "" {
		return false
	}
	rest := canonical
	for {
		idx := strings.Index(rest, "[meme:")
		if idx < 0 {
			return true
		}
		rest = rest[idx+len("[meme:"):]
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return true
		}
		mediaID := rest[:end]
		rest = rest[end+1:]
		if IsValidMediaID(mediaID) && !media.HasMedia(mediaID) {
			return false
		}
	}
}

// BuildOutgoingSegments parses a canonical string back into OneBot OutgoingSegments,
// encoding cached memes via base64:// so they work cleanly across separate Docker containers.
func BuildOutgoingSegments(canonical string, media *MediaStore) ([]platform.OutgoingSegment, error) {
	if canonical == "" {
		return nil, errors.New("empty canonical message")
	}
	var out []platform.OutgoingSegment
	rest := canonical
	for rest != "" {
		nextMeme := strings.Index(rest, "[meme:")
		nextFace := strings.Index(rest, "[face:")
		idx := -1
		kind := ""
		if nextMeme >= 0 && (nextFace < 0 || nextMeme < nextFace) {
			idx = nextMeme
			kind = "meme"
		} else if nextFace >= 0 {
			idx = nextFace
			kind = "face"
		}
		if idx < 0 {
			out = append(out, platform.OutgoingSegment{Kind: "text", Text: rest})
			break
		}
		if idx > 0 {
			out = append(out, platform.OutgoingSegment{Kind: "text", Text: rest[:idx]})
		}
		end := strings.IndexByte(rest[idx:], ']')
		if end < 0 {
			out = append(out, platform.OutgoingSegment{Kind: "text", Text: rest[idx:]})
			break
		}
		token := rest[idx : idx+end+1]
		rest = rest[idx+end+1:]

		if kind == "face" {
			id := token[len("[face:") : len(token)-1]
			if isDigits(id) {
				out = append(out, platform.OutgoingSegment{Kind: "face", FaceID: id})
			} else {
				out = append(out, platform.OutgoingSegment{Kind: "text", Text: token})
			}
			continue
		}

		mediaID := token[len("[meme:") : len(token)-1]
		if !IsValidMediaID(mediaID) {
			out = append(out, platform.OutgoingSegment{Kind: "text", Text: token})
			continue
		}
		data, _, err := media.LoadMedia(mediaID)
		if err != nil {
			return nil, fmt.Errorf("load cached meme %s: %w", mediaID, err)
		}
		out = append(out, platform.OutgoingSegment{
			Kind: "image",
			File: "base64://" + base64.StdEncoding.EncodeToString(data),
		})
	}
	return out, nil
}

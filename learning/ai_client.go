package learning

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	aiEmbedTimeout  = 250 * time.Millisecond // tight timeout on live reply path
	aiBatchTimeout  = 15 * time.Second       // generous timeout for background backfill
	aiOCRTimeout    = 10 * time.Second
	aiVisionTimeout = 30 * time.Second
)

// AIClient talks to the optional local bendan-ai sidecar (bge-small-zh ONNX embedding
// + RapidOCR) and optional local VLM endpoint for meme tagging. All methods fail fast
// and gracefully when endpoints are unset or temporarily offline.
type AIClient struct {
	baseURL    string
	visionURL  string
	visionModel string
	embedHTTP  *http.Client
	batchHTTP  *http.Client
	visionHTTP *http.Client
}

// AIConfig configures optional local embedding/OCR and VLM endpoints.
type AIConfig struct {
	SidecarURL  string // e.g. http://127.0.0.1:8099 (bge-small-zh + RapidOCR)
	VisionURL   string // e.g. http://127.0.0.1:11434 (Ollama on Windows RX 9060 XT)
	VisionModel string // e.g. qwen2.5vl:3b
}

// NewAIClient creates an AIClient when at least one endpoint is configured.
func NewAIClient(cfg AIConfig) *AIClient {
	base := strings.TrimRight(strings.TrimSpace(cfg.SidecarURL), "/")
	vis := strings.TrimRight(strings.TrimSpace(cfg.VisionURL), "/")
	model := strings.TrimSpace(cfg.VisionModel)
	if base == "" && vis == "" {
		return nil
	}
	return &AIClient{
		baseURL:     base,
		visionURL:   vis,
		visionModel: model,
		embedHTTP:   &http.Client{Timeout: aiEmbedTimeout},
		batchHTTP:   &http.Client{Timeout: aiBatchTimeout},
		visionHTTP:  &http.Client{Timeout: aiVisionTimeout},
	}
}

func (c *AIClient) HasEmbedding() bool { return c != nil && c.baseURL != "" }
func (c *AIClient) HasOCR() bool       { return c != nil && c.baseURL != "" }
func (c *AIClient) HasVision() bool    { return c != nil && c.visionURL != "" && c.visionModel != "" }

func (c *AIClient) Embed(ctx context.Context, text string) ([]float32, error) {
	if !c.HasEmbedding() || strings.TrimSpace(text) == "" {
		return nil, errors.New("embedding unavailable")
	}
	vecs, err := c.embedWithClient(ctx, c.embedHTTP, []string{text})
	if err != nil || len(vecs) == 0 {
		return nil, err
	}
	return vecs[0], nil
}

func (c *AIClient) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if !c.HasEmbedding() || len(texts) == 0 {
		return nil, errors.New("embedding unavailable")
	}
	return c.embedWithClient(ctx, c.batchHTTP, texts)
}

func (c *AIClient) embedWithClient(ctx context.Context, client *http.Client, texts []string) ([][]float32, error) {
	body, _ := json.Marshal(map[string]any{"texts": texts})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed status %d", resp.StatusCode)
	}
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return nil, err
	}
	for i := range out.Embeddings {
		normalizeL2(out.Embeddings[i])
	}
	return out.Embeddings, nil
}

func (c *AIClient) OCR(ctx context.Context, imageBase64 string) (string, error) {
	if !c.HasOCR() || imageBase64 == "" {
		return "", errors.New("ocr unavailable")
	}
	body, _ := json.Marshal(map[string]string{"image_base64": imageBase64})
	ctxReq, cancel := context.WithTimeout(ctx, aiOCRTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctxReq, http.MethodPost, c.baseURL+"/ocr", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.batchHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ocr status %d", resp.StatusCode)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Text), nil
}

// VisionTag calls an Ollama-compatible /api/generate vision endpoint on demand
// with short keep_alive so host GPU VRAM is released immediately when idle.
func (c *AIClient) VisionTag(ctx context.Context, imageBase64 string) (desc string, tags []string, err error) {
	if !c.HasVision() || imageBase64 == "" {
		return "", nil, errors.New("vision unavailable")
	}
	prompt := `请用极简中文总结这张QQ表情包，只输出JSON不要多余解释：{"desc":"一句话描述画面和文字","tags":["情绪或适用场景关键词1","关键词2","关键词3","关键词4"]}。例如：{"desc":"流汗黄豆写着确实","tags":["无语","确实","赞同","尴尬"]}`
	payload := map[string]any{
		"model":      c.visionModel,
		"prompt":     prompt,
		"images":     []string{imageBase64},
		"stream":     false,
		"format":     "json",
		"keep_alive": "2m",
		"options": map[string]any{
			"temperature": 0.2,
			"num_predict": 120,
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.visionURL+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.visionHTTP.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("vision status %d", resp.StatusCode)
	}
	var raw struct {
		Response string `json:"response"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return "", nil, err
	}
	var parsed struct {
		Desc string   `json:"desc"`
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw.Response)), &parsed); err != nil {
		return strings.TrimSpace(raw.Response), nil, nil
	}
	cleaned := make([]string, 0, len(parsed.Tags))
	for _, t := range parsed.Tags {
		t = strings.TrimSpace(t)
		if t != "" && !slices.Contains(cleaned, t) {
			cleaned = append(cleaned, t)
		}
	}
	return strings.TrimSpace(parsed.Desc), cleaned, nil
}

// PackFloat32 encodes a float32 vector into little-endian BYTEA for compact PostgreSQL storage.
func PackFloat32(v []float32) []byte {
	if len(v) == 0 {
		return nil
	}
	buf := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

// UnpackFloat32 decodes a little-endian BYTEA float32 vector.
func UnpackFloat32(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}

func normalizeL2(v []float32) {
	if len(v) == 0 {
		return
	}
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum <= 0 {
		return
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i := range v {
		v[i] *= inv
	}
}

// dotProduct4 computes dot product of equal-length L2-normalized float32 slices
// using 4-way loop unrolling for fast sequential CPU execution.
func dotProduct4(a, b []float32) float32 {
	n := len(a)
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+3 < n; i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	sum := (s0 + s1) + (s2 + s3)
	for ; i < n; i++ {
		sum += a[i] * b[i]
	}
	return sum
}

// vectorIndex stores L2-normalized embeddings in a contiguous float32 slab for
// cache-friendly ~1ms cosine similarity search over 10k+ entries with zero external DB extensions.
type vectorIndex[K comparable] struct {
	mu      sync.RWMutex
	dim     int
	keys    []K
	slot    map[K]int
	vectors []float32 // flat slab: len(keys) * dim
}

func newVectorIndex[K comparable]() *vectorIndex[K] {
	return &vectorIndex[K]{slot: make(map[K]int)}
}

func (v *vectorIndex[K]) Len() int {
	v.mu.RLock()
	n := len(v.keys)
	v.mu.RUnlock()
	return n
}

func (v *vectorIndex[K]) Has(key K) bool {
	v.mu.RLock()
	_, ok := v.slot[key]
	v.mu.RUnlock()
	return ok
}

func (v *vectorIndex[K]) Upsert(key K, vec []float32) {
	if len(vec) == 0 {
		return
	}
	cp := slices.Clone(vec)
	normalizeL2(cp)

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.dim == 0 {
		v.dim = len(cp)
	} else if v.dim != len(cp) {
		return
	}
	if idx, ok := v.slot[key]; ok {
		copy(v.vectors[idx*v.dim:(idx+1)*v.dim], cp)
		return
	}
	idx := len(v.keys)
	v.keys = append(v.keys, key)
	v.slot[key] = idx
	v.vectors = append(v.vectors, cp...)
}

func (v *vectorIndex[K]) Delete(key K) {
	v.mu.Lock()
	defer v.mu.Unlock()
	idx, ok := v.slot[key]
	if !ok {
		return
	}
	last := len(v.keys) - 1
	if idx != last {
		lastKey := v.keys[last]
		v.keys[idx] = lastKey
		v.slot[lastKey] = idx
		copy(v.vectors[idx*v.dim:(idx+1)*v.dim], v.vectors[last*v.dim:(last+1)*v.dim])
	}
	v.keys = v.keys[:last]
	v.vectors = v.vectors[:last*v.dim]
	delete(v.slot, key)
}

type vectorHit[K comparable] struct {
	Key        K
	Similarity float64
}

func (v *vectorIndex[K]) Search(query []float32, minSim float64, topK int) []vectorHit[K] {
	if len(query) == 0 || topK <= 0 {
		return nil
	}
	q := slices.Clone(query)
	normalizeL2(q)

	v.mu.RLock()
	dim := v.dim
	n := len(v.keys)
	if dim == 0 || n == 0 || len(q) != dim {
		v.mu.RUnlock()
		return nil
	}

	minSim32 := float32(minSim)
	top := make([]vectorHit[K], 0, topK+1)
	for i := 0; i < n; i++ {
		sim := dotProduct4(q, v.vectors[i*dim:(i+1)*dim])
		if sim < minSim32 {
			continue
		}
		hit := vectorHit[K]{Key: v.keys[i], Similarity: float64(sim)}
		if len(top) < topK {
			top = append(top, hit)
			if len(top) == topK {
				slices.SortFunc(top, func(a, b vectorHit[K]) int { return cmp.Compare(b.Similarity, a.Similarity) })
			}
		} else if hit.Similarity > top[topK-1].Similarity {
			top[topK-1] = hit
			for j := topK - 1; j > 0 && top[j].Similarity > top[j-1].Similarity; j-- {
				top[j], top[j-1] = top[j-1], top[j]
			}
		}
	}
	v.mu.RUnlock()

	if len(top) > 1 && len(top) < topK {
		slices.SortFunc(top, func(a, b vectorHit[K]) int { return cmp.Compare(b.Similarity, a.Similarity) })
	}
	return top
}

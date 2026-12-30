package learning

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sxyazi/bendan/platform"
)

//go:embed all:web/dist
var webDistFS embed.FS

const (
	sessionCookieName = "bendan_lc_session"
	sessionTTL        = 12 * time.Hour
)

// WebConfig configures the embedded learning-chat administration Web UI.
type WebConfig struct {
	Addr     string
	Username string
	Password string
	Secret   string
}

type webServer struct {
	engine   *Engine
	bot      platform.Bot
	username string
	password string
	secret   []byte
}

// NewWebHandler constructs an authenticated HTTP handler for the learning Web UI
// and its JSON API.
func NewWebHandler(engine *Engine, bot platform.Bot, cfg WebConfig) http.Handler {
	username := strings.TrimSpace(cfg.Username)
	if username == "" {
		username = "admin"
	}
	var secret []byte
	if strings.TrimSpace(cfg.Secret) != "" {
		secret = []byte(cfg.Secret)
	} else {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}

	srv := &webServer{
		engine:   engine,
		bot:      bot,
		username: username,
		password: cfg.Password,
		secret:   secret,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/learning/", http.StatusFound)
	})
	mux.HandleFunc("GET /learning", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/learning/", http.StatusFound)
	})
	mux.HandleFunc("POST /learning/api/login", srv.handleLogin)
	mux.HandleFunc("POST /learning/api/logout", srv.handleLogout)
	mux.HandleFunc("GET /learning/api/me", srv.requireAuth(srv.handleMe))
	mux.HandleFunc("GET /learning/api/overview", srv.requireAuth(srv.handleOverview))
	mux.HandleFunc("GET /learning/api/config/global", srv.requireAuth(srv.handleGetGlobalConfig))
	mux.HandleFunc("POST /learning/api/config/global", srv.requireAuth(srv.handlePostGlobalConfig))
	mux.HandleFunc("GET /learning/api/config/group", srv.requireAuth(srv.handleGetGroupConfig))
	mux.HandleFunc("POST /learning/api/config/group", srv.requireAuth(srv.handlePostGroupConfig))
	mux.HandleFunc("GET /learning/api/contexts", srv.requireAuth(srv.handleContexts))
	mux.HandleFunc("GET /learning/api/answers", srv.requireAuth(srv.handleAnswers))
	mux.HandleFunc("GET /learning/api/messages", srv.requireAuth(srv.handleMessages))
	mux.HandleFunc("GET /learning/api/blacklist", srv.requireAuth(srv.handleBlacklist))
	mux.HandleFunc("POST /learning/api/ban", srv.requireAuth(srv.handleBan))
	mux.HandleFunc("DELETE /learning/api/item", srv.requireAuth(srv.handleDeleteItem))
	mux.HandleFunc("GET /learning/api/media/{id}", srv.requireAuth(srv.handleMedia))

	distFS, err := fs.Sub(webDistFS, "web/dist")
	if err != nil {
		log.Printf("learning web dist fs unavailable: %v", err)
	} else {
		fileServer := http.StripPrefix("/learning/", http.FileServer(http.FS(distFS)))
		mux.HandleFunc("GET /learning/{path...}", func(w http.ResponseWriter, r *http.Request) {
			rel := strings.TrimPrefix(path.Clean("/"+r.PathValue("path")), "/")
			if rel == "" || rel == "." {
				srv.serveDistIndex(w, distFS)
				return
			}
			if _, statErr := fs.Stat(distFS, rel); statErr == nil {
				if strings.HasPrefix(rel, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
			srv.serveDistIndex(w, distFS)
		})
	}
	return mux
}

// StartWebServer starts the embedded Web UI HTTP server and shuts it down cleanly
// when ctx is cancelled.
func StartWebServer(ctx context.Context, engine *Engine, bot platform.Bot, cfg WebConfig) {
	if engine == nil {
		return
	}
	if strings.TrimSpace(cfg.Password) == "" {
		log.Printf("learning web ui disabled reason=password_empty (set LEARNING_WEB_PASSWORD to enable)")
		return
	}
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = "127.0.0.1:8080"
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           NewWebHandler(engine, bot, cfg),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("learning web ui listening addr=%q path=/learning/", addr)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("learning web ui stopped error=%v", err)
	}
}

func (s *webServer) signToken(username string, exp int64) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(username + "|" + strconv.FormatInt(exp, 10)))
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

func (s *webServer) verifyToken(token string) bool {
	payload, sigHex, ok := strings.Cut(token, ".")
	if !ok || payload == "" || sigHex == "" {
		return false
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	expected := mac.Sum(nil)
	if subtle.ConstantTimeCompare(sig, expected) != 1 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return false
	}
	user, expStr, ok := strings.Cut(string(raw), "|")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(user), []byte(s.username)) == 1
}

func (s *webServer) isAuthenticated(r *http.Request) bool {
	if cookie, err := r.Cookie(sessionCookieName); err == nil && s.verifyToken(cookie.Value) {
		return true
	}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return s.verifyToken(strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")))
	}
	return false
}

func (s *webServer) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "登录状态已失效，请重新登录"})
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *webServer) serveDistIndex(w http.ResponseWriter, distFS fs.FS) {
	data, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.Error(w, "Web UI assets not built", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (s *webServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(body.Username), []byte(s.username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.password)) == 1
	if !userOK || !passOK {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "用户名或密码不正确"})
		return
	}
	exp := time.Now().Add(sessionTTL).Unix()
	token := s.signToken(s.username, exp)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": s.username})
}

func (s *webServer) handleLogout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *webServer) handleMe(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"username": s.username})
}

func (s *webServer) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	stats, err := s.engine.Stats(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	connected := false
	if s.bot != nil {
		if provider, ok := s.bot.(platform.RuntimeStatusProvider); ok {
			connected = provider.RuntimeStatus().Connected
		}
	}

	// Merge live OneBot groups with groups already known in PostgreSQL.
	groupMap := make(map[string]string)
	if s.bot != nil {
		if provider, ok := s.bot.(platform.GroupInfoProvider); ok {
			if live, err := provider.ListGroups(ctx); err == nil {
				for _, g := range live {
					groupMap[g.ID] = g.Name
				}
			}
		}
	}
	if stored, err := s.engine.Store().ListConfiguredGroups(ctx); err == nil {
		for _, gid := range stored {
			if _, ok := groupMap[gid]; !ok {
				groupMap[gid] = ""
			}
		}
	}
	groups := make([]platform.GroupInfo, 0, len(groupMap))
	for gid, name := range groupMap {
		groups = append(groups, platform.GroupInfo{ID: gid, Name: name})
	}
	slices.SortFunc(groups, func(a, b platform.GroupInfo) int {
		return strings.Compare(a.ID, b.ID)
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"connected":     connected,
		"stats":         stats,
		"global_config": s.engine.GlobalConfig(),
		"groups":        groups,
	})
}

func (s *webServer) handleGetGlobalConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.GlobalConfig())
}

func (s *webServer) handlePostGlobalConfig(w http.ResponseWriter, r *http.Request) {
	var cfg GlobalConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "配置格式无效：" + err.Error()})
		return
	}
	if err := s.engine.UpdateGlobalConfig(r.Context(), cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存全局配置失败：" + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": s.engine.GlobalConfig()})
}

func (s *webServer) handleGetGroupConfig(w http.ResponseWriter, r *http.Request) {
	gid := strings.TrimSpace(r.URL.Query().Get("group_id"))
	if gid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 group_id 参数"})
		return
	}
	writeJSON(w, http.StatusOK, s.engine.GroupConfig(r.Context(), gid))
}

func (s *webServer) handlePostGroupConfig(w http.ResponseWriter, r *http.Request) {
	var cfg GroupConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "分群配置格式无效：" + err.Error()})
		return
	}
	cfg.GroupID = strings.TrimSpace(cfg.GroupID)
	if cfg.GroupID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "群号不能为空"})
		return
	}
	if err := s.engine.UpdateGroupConfig(r.Context(), cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存分群配置失败：" + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": s.engine.GroupConfig(r.Context(), cfg.GroupID)})
}

func parsePageParams(r *http.Request) (page, perPage int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ = strconv.Atoi(r.URL.Query().Get("per_page"))
	return clampPage(page, perPage)
}

func (s *webServer) handleContexts(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := s.engine.Store().QueryContexts(r.Context(), q, page, perPage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *webServer) handleAnswers(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	ctxID, _ := strconv.ParseInt(r.URL.Query().Get("context_id"), 10, 64)
	gid := strings.TrimSpace(r.URL.Query().Get("group_id"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := s.engine.Store().QueryAnswers(r.Context(), ctxID, gid, q, page, perPage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *webServer) handleMessages(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	gid := strings.TrimSpace(r.URL.Query().Get("group_id"))
	uid := strings.TrimSpace(r.URL.Query().Get("user_id"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := s.engine.Store().QueryMessages(r.Context(), gid, uid, q, page, perPage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *webServer) handleBlacklist(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := s.engine.Store().QueryBlacklist(r.Context(), q, page, perPage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *webServer) handleBan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type        string `json:"type"` // "message", "context", "answer", "keyword"
		ID          int64  `json:"id"`
		Keywords    string `json:"keywords"`
		GroupID     string `json:"group_id"`
		ForceGlobal bool   `json:"force_global"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}

	ctx := r.Context()
	kw := strings.TrimSpace(body.Keywords)
	gid := strings.TrimSpace(body.GroupID)
	forceGlobal := body.ForceGlobal

	switch body.Type {
	case "message":
		m, err := s.engine.Store().GetMessageByID(ctx, body.ID)
		if err != nil || m == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该聊天记录"})
			return
		}
		kw = m.Keywords
		gid = m.GroupID
	case "context":
		c, err := s.engine.Store().GetContextByID(ctx, body.ID)
		if err != nil || c == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该上文记录"})
			return
		}
		kw = c.Keywords
		forceGlobal = true
	case "answer":
		a, err := s.engine.Store().GetAnswerByID(ctx, body.ID)
		if err != nil || a == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该回复记录"})
			return
		}
		kw = a.Keywords
		gid = a.GroupID
	case "keyword":
		if kw == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请输入要禁用的关键词"})
			return
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不支持的禁用类型"})
		return
	}

	globalPromoted, err := s.engine.BanKeyword(ctx, kw, gid, forceGlobal)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写入黑名单失败：" + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "keywords": kw, "global_ban": globalPromoted})
}

func (s *webServer) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	itemType := r.URL.Query().Get("type")
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的记录 ID"})
		return
	}

	ctx := r.Context()
	switch itemType {
	case "message":
		err = s.engine.Store().DeleteMessageByID(ctx, id)
	case "context":
		err = s.engine.Store().DeleteContextByID(ctx, id)
		if err == nil {
			s.engine.InvalidateCaches()
		}
	case "answer":
		err = s.engine.Store().DeleteAnswerByID(ctx, id)
	case "blacklist":
		err = s.engine.Store().DeleteBlacklistByID(ctx, id)
		if err == nil {
			s.engine.InvalidateCaches()
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不支持的删除类型"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "删除失败：" + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *webServer) handleMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !IsValidMediaID(id) {
		http.Error(w, "invalid media id", http.StatusBadRequest)
		return
	}
	data, mimeType, err := s.engine.Media().LoadMedia(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}

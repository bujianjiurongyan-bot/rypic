package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/cache"
	"gitee.com/bujianjiurongyan/rypic/internal/cover"
	"gitee.com/bujianjiurongyan/rypic/internal/library"
	"gitee.com/bujianjiurongyan/rypic/internal/pages"
	"gitee.com/bujianjiurongyan/rypic/internal/scanner"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
	"gitee.com/bujianjiurongyan/rypic/internal/web"
)

func (s *Server) logf(format string, args ...any) {
	log.Printf(format, args...)
}

// GatewayPrefix 必须与 manifest 的 appname 以及 ui/config 中的 gatewayPrefix 保持一致。
const GatewayPrefix = "/app/rypic"

type Options struct {
	DataDir    string
	SocketPath string
	DB         *store.Store
	Libraries  *library.Manager
	Scanner    *scanner.Scanner
	Covers     *cover.Cache
	Pages      *pages.Cache
	Cache      *cache.Manager
}

type Server struct {
	version string
	opts    Options
	started time.Time
	handler http.Handler
}

func New(version string, opts Options) *Server {
	s := &Server{version: version, opts: opts, started: time.Now()}

	staticFS, err := fs.Sub(web.Assets, "static")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(staticFS))

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/env", s.handleEnv)
	mux.HandleFunc("GET /api/libraries", s.handleListLibraries)
	mux.HandleFunc("POST /api/libraries", requireAdmin(s.handleCreateLibrary))
	mux.HandleFunc("DELETE /api/libraries/{id}", requireAdmin(s.handleDeleteLibrary))
	mux.HandleFunc("PATCH /api/libraries/{id}", requireAdmin(s.handleRenameLibrary))
	mux.HandleFunc("POST /api/libraries/{id}/scan", requireAdmin(s.handleStartScan))
	mux.HandleFunc("POST /api/libraries/{id}/scan/cancel", requireAdmin(s.handleCancelScan))
	mux.HandleFunc("GET /api/libraries/{id}/scan", s.handleScanStatus)
	mux.HandleFunc("GET /api/libraries/{id}/failures", s.handleScanFailures)
	mux.HandleFunc("GET /api/shelf", s.handleShelf)
	mux.HandleFunc("GET /api/series/{id}", s.handleSeriesDetail)
	mux.HandleFunc("POST /api/books/{id}/read", s.handleSetBookRead)
	mux.HandleFunc("GET /api/cache", s.handleCacheStats)
	mux.HandleFunc("POST /api/cache/clear", requireAdmin(s.handleClearCache))
	mux.HandleFunc("GET /api/books/{id}", s.handleBookDetail)
	mux.HandleFunc("GET /api/books/{id}/cover", s.handleBookCover)
	mux.HandleFunc("GET /api/books/{id}/pages/{page}", s.handlePageImage)
	mux.HandleFunc("PUT /api/books/{id}/progress", s.handleSaveProgress)
	mux.HandleFunc("PUT /api/books/{id}/direction", s.handleSetDirection)
	mux.HandleFunc("PUT /api/books/{id}/mode", s.handleSetMode)
	mux.Handle("/", noCacheStatic(fileServer))

	s.handler = securityHeaders(guardMutations(s.withGatewayPrefix(mux)))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// withGatewayPrefix 兼容两种访问方式：
//   - 经统一网关：/app/rypic/xxx，需要先剥掉前缀
//   - 本机调试：/xxx
func (s *Server) withGatewayPrefix(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == GatewayPrefix || strings.HasPrefix(p, GatewayPrefix+"/") {
			trimmed := strings.TrimPrefix(p, GatewayPrefix)
			if trimmed == "" {
				trimmed = "/"
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = trimmed
			r2.Header.Set("X-Rypic-Original-Path", p)
			next.ServeHTTP(w, r2)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders 补两条低成本的响应头：
//   - nosniff 阻止浏览器把响应猜成别的类型；
//   - CORP 只允许同源引用，避免别的站点用 <img> 探测书架里的页图。
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// isAdmin 判断这次请求是不是管理员：飞牛网关会带 X-Trim-Userid 与
// X-Trim-Isadmin；完全没有网关头说明是本机调试，按可信处理。
func isAdmin(r *http.Request) bool {
	if r.Header.Get("X-Trim-Userid") == "" {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Trim-Isadmin"), "true")
}

// requireAdmin 把管理类接口限制为管理员：增删改库、扫描、清缓存。
// 书架、阅读与进度不做限制，普通用户照常看自己的书。
func requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isAdmin(r) {
			writeError(w, http.StatusForbidden, "仅管理员可以修改库设置")
			return
		}
		next(w, r)
	}
}

// guardMutations 挡住来源不明的写请求，防跨站请求伪造（CSRF）。
// 应用自己没有登录态，但请求会带着网关的会话 Cookie，别的网站只要放一个表单
// 就能触发「开始扫描」「清理缓存」这类不需要请求体的 POST。
func guardMutations(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isMutatingMethod(r.Method) && !trustedMutation(r) {
			writeError(w, http.StatusForbidden, "拒绝来源不明的写请求")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// trustedMutation 按可靠性依次判断：
//   - 浏览器明确声明 cross-site：一律拒绝；
//   - 浏览器声明 same-origin/same-site：放行；
//   - 没有 Sec-Fetch-Site 的是非浏览器调用，要求 JSON 请求体或自定义头，
//     这两者跨站表单都设置不了。
func trustedMutation(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site":
		return false
	case "same-origin", "same-site":
		return true
	}
	if r.Header.Get("X-Rypic-Request") != "" {
		return true
	}
	ct := r.Header.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.EqualFold(strings.TrimSpace(ct), "application/json")
}

// noCacheStatic 给内嵌静态资源关闭缓存。
// 资源只在应用升级时变化，体积很小；如果让浏览器缓存旧的 JS/CSS，
// 升级后会出现新 HTML 配旧脚本的情况，排查成本远高于重新下载几十 KB。
func noCacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// handleHealth 默认只回运行状态；进程号、绝对路径、数据库体量要管理员显式
// 带上 ?detail=1 才返回，避免这些信息被随手探测到。
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{
		"ok":      true,
		"app":     "rypic",
		"version": s.version,
		"uptime":  int(time.Since(s.started).Seconds()),
		"time":    time.Now().Format(time.RFC3339),
	}
	if r.URL.Query().Get("detail") != "1" || !isAdmin(r) {
		writeJSON(w, payload)
		return
	}
	payload["go"] = runtime.Version()
	payload["os"] = runtime.GOOS
	payload["arch"] = runtime.GOARCH
	payload["pid"] = os.Getpid()
	payload["data_dir"] = s.opts.DataDir
	if s.opts.DB != nil {
		payload["db"] = s.dbStatus()
	}
	writeJSON(w, payload)
}

// dbStatus 返回数据库结构与体量，用于状态页排查。
func (s *Server) dbStatus() map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out := map[string]any{"path": s.opts.DB.Path()}
	if v, err := s.opts.DB.SchemaVersion(ctx); err != nil {
		out["error"] = err.Error()
	} else {
		out["schema_version"] = v
	}
	if n, err := s.opts.DB.CountBooks(ctx); err == nil {
		out["books"] = n
	}
	return out
}

// handleEnv 回显网关身份，方便排查前缀与用户识别。
// data_dir/socket/授权目录属于主机内部信息，只在 ?detail=1 时返回。
func (s *Server) handleEnv(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{
		"appname":     os.Getenv("TRIM_APPNAME"),
		"appver":      os.Getenv("TRIM_APPVER"),
		"app_status":  os.Getenv("TRIM_APP_STATUS"),
		"sys_version": os.Getenv("TRIM_SYS_VERSION"),
		"sys_arch":    os.Getenv("TRIM_SYS_ARCH"),
		"gateway": map[string]string{
			"user_id":  r.Header.Get("X-Trim-Userid"),
			"username": r.Header.Get("X-Trim-Username"),
			"is_admin": r.Header.Get("X-Trim-Isadmin"),
		},
		"request": map[string]string{
			"path":          r.URL.Path,
			"original_path": headerOr(r, "X-Rypic-Original-Path", r.URL.Path),
		},
	}
	if r.URL.Query().Get("detail") == "1" && isAdmin(r) {
		payload["data_dir"] = s.opts.DataDir
		payload["socket"] = s.opts.SocketPath
		if s.opts.Libraries != nil {
			payload["authorized"] = s.opts.Libraries.Authorized()
		}
	}
	writeJSON(w, payload)
}

func headerOr(r *http.Request, key, fallback string) string {
	if v := r.Header.Get(key); v != "" {
		return v
	}
	return fallback
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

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
	mux.HandleFunc("POST /api/libraries", s.handleCreateLibrary)
	mux.HandleFunc("DELETE /api/libraries/{id}", s.handleDeleteLibrary)
	mux.HandleFunc("PATCH /api/libraries/{id}", s.handleRenameLibrary)
	mux.HandleFunc("POST /api/libraries/{id}/scan", s.handleStartScan)
	mux.HandleFunc("POST /api/libraries/{id}/scan/cancel", s.handleCancelScan)
	mux.HandleFunc("GET /api/libraries/{id}/scan", s.handleScanStatus)
	mux.HandleFunc("GET /api/libraries/{id}/failures", s.handleScanFailures)
	mux.HandleFunc("GET /api/shelf", s.handleShelf)
	mux.HandleFunc("GET /api/series/hidden", s.handleHiddenSeries)
	mux.HandleFunc("GET /api/series/{id}", s.handleSeriesDetail)
	mux.HandleFunc("POST /api/series/{id}/hidden", s.handleSetSeriesHidden)
	mux.HandleFunc("POST /api/series/{id}/favorite", s.handleSetSeriesFavorite)
	mux.HandleFunc("POST /api/books/{id}/read", s.handleSetBookRead)
	mux.HandleFunc("GET /api/cache", s.handleCacheStats)
	mux.HandleFunc("POST /api/cache/clear", s.handleClearCache)
	mux.HandleFunc("GET /api/books/{id}", s.handleBookDetail)
	mux.HandleFunc("GET /api/books/{id}/cover", s.handleBookCover)
	mux.HandleFunc("GET /api/books/{id}/pages/{page}", s.handlePageImage)
	mux.HandleFunc("PUT /api/books/{id}/progress", s.handleSaveProgress)
	mux.HandleFunc("PUT /api/books/{id}/direction", s.handleSetDirection)
	mux.HandleFunc("PUT /api/books/{id}/mode", s.handleSetMode)
	mux.Handle("/", noCacheStatic(fileServer))

	s.handler = s.withGatewayPrefix(mux)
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

// noCacheStatic 给内嵌静态资源关闭缓存。
// 资源只在应用升级时变化，体积很小；如果让浏览器缓存旧的 JS/CSS，
// 升级后会出现新 HTML 配旧脚本的情况，排查成本远高于重新下载几十 KB。
func noCacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	payload := map[string]any{
		"ok":       true,
		"app":      "rypic",
		"version":  s.version,
		"uptime":   int(time.Since(s.started).Seconds()),
		"time":     time.Now().Format(time.RFC3339),
		"go":       runtime.Version(),
		"os":       runtime.GOOS,
		"arch":     runtime.GOARCH,
		"pid":      os.Getpid(),
		"data_dir": s.opts.DataDir,
	}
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

func (s *Server) handleEnv(w http.ResponseWriter, r *http.Request) {
	authorizedPaths := []string{}
	if s.opts.Libraries != nil {
		authorizedPaths = s.opts.Libraries.Authorized()
	}
	writeJSON(w, map[string]any{
		"appname":     os.Getenv("TRIM_APPNAME"),
		"appver":      os.Getenv("TRIM_APPVER"),
		"app_status":  os.Getenv("TRIM_APP_STATUS"),
		"app_dest":    os.Getenv("TRIM_APPDEST"),
		"data_dir":    s.opts.DataDir,
		"socket":      s.opts.SocketPath,
		"sys_version": os.Getenv("TRIM_SYS_VERSION"),
		"sys_arch":    os.Getenv("TRIM_SYS_ARCH"),
		"run_user":    os.Getenv("TRIM_RUN_USERNAME"),
		"authorized":  authorizedPaths,
		"gateway": map[string]string{
			"user_id":  r.Header.Get("X-Trim-Userid"),
			"username": r.Header.Get("X-Trim-Username"),
			"is_admin": r.Header.Get("X-Trim-Isadmin"),
		},
		"request": map[string]string{
			"path":          r.URL.Path,
			"original_path": headerOr(r, "X-Rypic-Original-Path", r.URL.Path),
			"host":          r.Host,
		},
	})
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

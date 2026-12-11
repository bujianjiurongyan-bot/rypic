package server

import "net/http"

// handleCacheStats 返回缓存占用。
func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	if s.opts.Cache == nil {
		writeError(w, http.StatusServiceUnavailable, "缓存管理未启用")
		return
	}
	stats, err := s.opts.Cache.Usage()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{
		"bytes":       stats.Bytes,
		"files":       stats.Files,
		"limit_bytes": s.opts.Cache.Limit(),
	})
}

// handleClearCache 清空封面与页图缓存（可随时重建）。
func (s *Server) handleClearCache(w http.ResponseWriter, r *http.Request) {
	if s.opts.Cache == nil {
		writeError(w, http.StatusServiceUnavailable, "缓存管理未启用")
		return
	}
	if err := s.opts.Cache.Clear(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

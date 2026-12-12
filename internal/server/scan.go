package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/scanner"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// scanJobView 是对外的扫描任务结构。
type scanJobView struct {
	ID         int64      `json:"id"`
	LibraryID  int64      `json:"library_id"`
	Status     string     `json:"status"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
	Current    string     `json:"current"`
	Error      string     `json:"error"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// scanFailureView 是扫描失败文件的对外结构。
type scanFailureView struct {
	Path      string    `json:"path"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

func toScanJobView(j store.ScanJob) scanJobView {
	return scanJobView{
		ID: j.ID, LibraryID: j.LibraryID, Status: j.Status,
		Total: j.Total, Done: j.Done, Current: j.Current, Error: j.Error,
		StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
	}
}

// handleStartScan 触发一次异步扫描，立即返回 202。
// 扫描进度通过 GET /api/libraries/{id}/scan 轮询。
func (s *Server) handleStartScan(w http.ResponseWriter, r *http.Request) {
	if s.opts.Scanner == nil || s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "扫描未启用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "库 ID 无效")
		return
	}
	if _, err := s.opts.DB.GetLibrary(r.Context(), id); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}

	// 请求结束后 handler 的 ctx 会被取消，扫描需要独立生命周期。
	ctx := context.WithoutCancel(r.Context())
	go func() {
		_, err := s.opts.Scanner.Scan(ctx, id, scanner.Options{})
		if err != nil && !errors.Is(err, scanner.ErrScanning) {
			// 失败详情已写入 scan_job，这里只做兜底记录。
			s.logf("扫描库 %d 失败: %v", id, err)
		}
	}()

	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]any{"started": true, "library_id": id})
}

// handleCancelScan 取消该库正在进行的扫描。
func (s *Server) handleCancelScan(w http.ResponseWriter, r *http.Request) {
	if s.opts.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "扫描未启用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "库 ID 无效")
		return
	}
	if !s.opts.Scanner.Cancel(id) {
		writeError(w, http.StatusConflict, "该库没有正在进行的扫描")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleScanFailures 返回该库最近一次扫描处理失败的文件（FR-25）。
func (s *Server) handleScanFailures(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "库 ID 无效")
		return
	}
	if _, err := s.opts.DB.GetLibrary(r.Context(), id); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.opts.DB.ListScanFailures(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.opts.DB.CountScanFailures(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]scanFailureView, 0, len(items))
	for _, it := range items {
		out = append(out, scanFailureView{Path: it.Path, Reason: it.Reason, CreatedAt: it.CreatedAt})
	}
	writeJSON(w, map[string]any{"failures": out, "total": total})
}

// handleScanStatus 返回该库最近一次扫描任务。
func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "库 ID 无效")
		return
	}
	job, err := s.opts.DB.LatestScanJob(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, toScanJobView(*job))
}

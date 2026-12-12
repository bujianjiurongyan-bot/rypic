package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"gitee.com/bujianjiurongyan/rypic/internal/pages"
)

// directionKey 是每本书独立的阅读方向设置键。
func directionKey(bookID int64) string {
	return fmt.Sprintf("book:%d:direction", bookID)
}

// 阅读模式：单页翻页，或条漫那样的竖向连续滚动。
const (
	modeSingle = "single"
	modeScroll = "scroll"
)

func modeKey(bookID int64) string {
	return fmt.Sprintf("book:%d:mode", bookID)
}

// bookMode 读取已保存的阅读模式：空字符串表示用户还没选过，
// 交由前端按首屏比例自动判断（长条漫直接进条漫模式）。
func (s *Server) bookMode(r *http.Request, bookID int64) string {
	if s.opts.DB == nil {
		return ""
	}
	v, err := s.opts.DB.Setting(r.Context(), modeKey(bookID))
	if err != nil || (v != modeSingle && v != modeScroll) {
		return ""
	}
	return v
}

// handleSetMode 保存某本书的阅读模式。
func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "卷 ID 无效")
		return
	}
	var payload struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if payload.Mode != modeSingle && payload.Mode != modeScroll {
		writeError(w, http.StatusBadRequest, "模式只能是 single 或 scroll")
		return
	}
	if err := s.opts.DB.SetSetting(r.Context(), modeKey(id), payload.Mode); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bookDirection 读取阅读方向，默认从右到左（日漫习惯）。
func (s *Server) bookDirection(r *http.Request, bookID int64) string {
	if s.opts.DB == nil {
		return "rtl"
	}
	v, err := s.opts.DB.Setting(r.Context(), directionKey(bookID))
	if err != nil || (v != "rtl" && v != "ltr") {
		return "rtl"
	}
	return v
}

// handlePageImage 输出某一页的图像。
func (s *Server) handlePageImage(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil || s.opts.Pages == nil {
		writeError(w, http.StatusServiceUnavailable, "阅读服务未启用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "卷 ID 无效")
		return
	}
	page, err := strconv.Atoi(r.PathValue("page"))
	if err != nil || page <= 0 {
		writeError(w, http.StatusBadRequest, "页码无效")
		return
	}

	book, err := s.opts.DB.GetBook(r.Context(), id)
	if err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	if book.PageCount > 0 && page > book.PageCount {
		writeError(w, http.StatusNotFound, "页码超出范围")
		return
	}

	path, contentType, err := s.opts.Pages.Get(r.Context(), *book, page)
	if err != nil {
		if errors.Is(err, pages.ErrNoPage) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	// 页图内容不可变（源文件变化会被扫描识别），可以放心长缓存。
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeFile(w, r, path)
}

// handleSaveProgress 保存阅读进度。
func (s *Server) handleSaveProgress(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "卷 ID 无效")
		return
	}
	var payload struct {
		Page    int     `json:"page"`
		Percent float64 `json:"percent"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if payload.Page <= 0 {
		writeError(w, http.StatusBadRequest, "页码无效")
		return
	}
	if err := s.opts.DB.SaveProgress(r.Context(), id, payload.Page, payload.Percent); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetBookRead 标记整卷已读 / 未读；已读等价于把进度推到最后一页。
func (s *Server) handleSetBookRead(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "卷 ID 无效")
		return
	}
	var payload struct {
		Read bool `json:"read"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := s.opts.DB.SetBookRead(r.Context(), id, payload.Read); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetDirection 保存某本书的阅读方向。
func (s *Server) handleSetDirection(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "卷 ID 无效")
		return
	}
	var payload struct {
		Direction string `json:"direction"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if payload.Direction != "rtl" && payload.Direction != "ltr" {
		writeError(w, http.StatusBadRequest, "方向只能是 rtl 或 ltr")
		return
	}
	if err := s.opts.DB.SetSetting(r.Context(), directionKey(id), payload.Direction); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

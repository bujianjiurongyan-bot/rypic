package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gitee.com/bujianjiurongyan/rypic/internal/pages"
)

// directionKey 是每本书独立的阅读方向设置键。
func directionKey(bookID int64) string {
	return fmt.Sprintf("book:%d:direction", bookID)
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

// handleBookPDF 以 Range 方式输出原始 PDF，供前端 pdf.js 渲染文字/矢量版。
// 图像型 PDF 不走这里，直接由 handlePageImage 出整页原图。
func (s *Server) handleBookPDF(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "卷 ID 无效")
		return
	}
	book, err := s.opts.DB.GetBook(r.Context(), id)
	if err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	if !strings.EqualFold(book.Format, "pdf") {
		writeError(w, http.StatusNotFound, "该卷不是 PDF")
		return
	}

	f, err := os.Open(book.Path)
	if err != nil {
		writeError(w, http.StatusNotFound, "源文件不存在或无法读取")
		return
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取文件信息失败")
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	// 源文件变化会被扫描识别并更新记录，可以放心长缓存。
	w.Header().Set("Cache-Control", "private, max-age=604800")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// ServeContent 负责 Range、If-Modified-Since 与 206 分段响应。
	http.ServeContent(w, r, filepath.Base(book.Path), st.ModTime(), f)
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

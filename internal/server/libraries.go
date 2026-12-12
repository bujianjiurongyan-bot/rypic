package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/library"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// maxLibraryNameRunes 限制库名称长度，避免列表被超长名字撑坏。
const maxLibraryNameRunes = 40

// libraryView 是对外的库目录结构，避免直接暴露内部字段变化。
type libraryView struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	RootPath  string    `json:"root_path"`
	CreatedAt time.Time `json:"created_at"`
}

func toLibraryView(l store.Library) libraryView {
	return libraryView{ID: l.ID, Name: l.Name, RootPath: l.RootPath, CreatedAt: l.CreatedAt}
}

func (s *Server) handleListLibraries(w http.ResponseWriter, r *http.Request) {
	if s.opts.Libraries == nil {
		writeError(w, http.StatusServiceUnavailable, "库管理未启用")
		return
	}
	libs, err := s.opts.Libraries.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]libraryView, 0, len(libs))
	for _, l := range libs {
		views = append(views, toLibraryView(l))
	}
	writeJSON(w, map[string]any{
		"libraries":  views,
		"authorized": s.opts.Libraries.Authorized(),
	})
}

func (s *Server) handleCreateLibrary(w http.ResponseWriter, r *http.Request) {
	if s.opts.Libraries == nil {
		writeError(w, http.StatusServiceUnavailable, "库管理未启用")
		return
	}
	var payload struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if len([]rune(strings.TrimSpace(payload.Name))) > maxLibraryNameRunes {
		writeError(w, http.StatusBadRequest, "库名称最多 "+strconv.Itoa(maxLibraryNameRunes)+" 个字")
		return
	}

	lib, err := s.opts.Libraries.Add(r.Context(), payload.Name, payload.Path)
	if err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, toLibraryView(*lib))
}

// handleRenameLibrary 修改库名称：只改数据库里的显示名，不动磁盘目录。
func (s *Server) handleRenameLibrary(w http.ResponseWriter, r *http.Request) {
	if s.opts.Libraries == nil {
		writeError(w, http.StatusServiceUnavailable, "库管理未启用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "库 ID 无效")
		return
	}
	var payload struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "库名称不能为空")
		return
	}
	if len([]rune(name)) > maxLibraryNameRunes {
		writeError(w, http.StatusBadRequest, "库名称最多 "+strconv.Itoa(maxLibraryNameRunes)+" 个字")
		return
	}
	if err := s.opts.Libraries.Rename(r.Context(), id, name); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	if s.opts.Libraries == nil {
		writeError(w, http.StatusServiceUnavailable, "库管理未启用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "库 ID 无效")
		return
	}
	if err := s.opts.Libraries.Remove(r.Context(), id); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// libraryErrorStatus 把领域错误映射为 HTTP 状态码。
func libraryErrorStatus(err error) int {
	switch {
	case errors.Is(err, library.ErrNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, library.ErrInvalidPath), errors.Is(err, library.ErrNotDirectory), errors.Is(err, library.ErrInvalidName):
		return http.StatusBadRequest
	case errors.Is(err, store.ErrDuplicate):
		return http.StatusConflict
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

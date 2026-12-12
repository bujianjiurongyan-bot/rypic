package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/cover"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

type readingView struct {
	BookID      int64     `json:"book_id"`
	BookTitle   string    `json:"book_title"`
	SeriesID    int64     `json:"series_id"`
	SeriesTitle string    `json:"series_title"`
	Page        int       `json:"page"`
	Percent     float64   `json:"percent"`
	UpdatedAt   time.Time `json:"updated_at"`
	Cover       string    `json:"cover"`
}

type seriesView struct {
	ID          int64      `json:"id"`
	Title       string     `json:"title"`
	Writer      string     `json:"writer"`
	BookCount   int        `json:"book_count"`
	ReadCount   int        `json:"read_count"`
	Favorite    bool       `json:"favorite"`
	LastReadAt  *time.Time `json:"last_read_at"`
	CoverBookID *int64     `json:"cover_book_id"`
	Cover       string     `json:"cover"`
	LibraryID   int64      `json:"library_id"`
	LibraryName string     `json:"library_name"`
}

type bookView struct {
	ID        int64     `json:"id"`
	SeriesID  int64     `json:"series_id"`
	Title     string    `json:"title"`
	Volume    string    `json:"volume"`
	Format    string    `json:"format"`
	PageCount int       `json:"page_count"`
	PDFMode   string    `json:"pdf_mode"`
	Page      int       `json:"page"`
	Percent   float64   `json:"percent"`
	Read      bool      `json:"read"`
	AddedAt   time.Time `json:"added_at"`
	Cover     string    `json:"cover"`
	Direction string    `json:"direction,omitempty"`
	Mode      string    `json:"mode,omitempty"`
}

func coverURL(bookID int64) string {
	return "api/books/" + strconv.FormatInt(bookID, 10) + "/cover"
}

// handleShelf 返回书架：继续阅读 + 系列列表。
func (s *Server) handleShelf(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	ctx := r.Context()

	var libraryID int64
	if v := r.URL.Query().Get("library"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "库参数无效")
			return
		}
		libraryID = id
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	keyword := strings.TrimSpace(r.URL.Query().Get("q"))
	sortBy := r.URL.Query().Get("sort")

	// 继续阅读只在首屏、无搜索时展示。
	continueList := make([]readingView, 0, 8)
	if offset == 0 && keyword == "" {
		reading, err := s.opts.DB.ListContinueReading(ctx, 8)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, item := range reading {
			continueList = append(continueList, readingView{
				BookID: item.BookID, BookTitle: item.BookTitle,
				SeriesID: item.SeriesID, SeriesTitle: item.SeriesTitle,
				Page: item.Page, Percent: item.Percent, UpdatedAt: item.UpdatedAt,
				Cover: coverURL(item.BookID),
			})
		}
	}

	series, total, err := s.opts.DB.ListShelf(ctx, store.ShelfQuery{
		LibraryID: libraryID,
		Keyword:   keyword,
		Sort:      sortBy,
		OnlyFav:   r.URL.Query().Get("favorite") == "1",
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	views := make([]seriesView, 0, len(series))
	for _, item := range series {
		v := seriesView{
			ID: item.ID, Title: item.Title, Writer: item.Writer,
			BookCount: item.BookCount, ReadCount: item.ReadBookCount, Favorite: item.Favorite,
			LastReadAt: item.LastReadAt, CoverBookID: item.CoverBookID,
			LibraryID: item.LibraryID, LibraryName: item.LibraryName,
		}
		if item.CoverBookID != nil {
			v.Cover = coverURL(*item.CoverBookID)
		}
		views = append(views, v)
	}

	writeJSON(w, map[string]any{
		"continue": continueList,
		"series":   views,
		"total":    total,
		"offset":   offset,
		"limit":    limit,
		"q":        keyword,
		"sort":     sortBy,
		"has_more": offset+len(views) < total,
	})
}

// handleSetSeriesHidden 从书架移除 / 恢复到书架（不动原始文件）。
func (s *Server) handleSetSeriesHidden(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "系列 ID 无效")
		return
	}
	var payload struct {
		Hidden bool `json:"hidden"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := s.opts.DB.HideSeries(r.Context(), id, payload.Hidden); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetSeriesFavorite 收藏 / 取消收藏（只改标记，不动原始文件）。
func (s *Server) handleSetSeriesFavorite(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "系列 ID 无效")
		return
	}
	var payload struct {
		Favorite bool `json:"favorite"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := s.opts.DB.SetSeriesFavorite(r.Context(), id, payload.Favorite); err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleHiddenSeries 返回已从书架移除的系列。
func (s *Server) handleHiddenSeries(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	var libraryID int64
	if v := r.URL.Query().Get("library"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "库参数无效")
			return
		}
		libraryID = id
	}
	list, err := s.opts.DB.ListHiddenSeries(r.Context(), libraryID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]seriesView, 0, len(list))
	for _, item := range list {
		v := seriesView{ID: item.ID, Title: item.Title, Writer: item.Writer}
		if item.CoverBookID != nil {
			v.Cover = coverURL(*item.CoverBookID)
		}
		views = append(views, v)
	}
	writeJSON(w, map[string]any{"series": views})
}

// handleSeriesDetail 返回系列详情与各卷进度。
func (s *Server) handleSeriesDetail(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "系列 ID 无效")
		return
	}
	series, err := s.opts.DB.GetSeries(r.Context(), id)
	if err != nil {
		writeError(w, libraryErrorStatus(err), err.Error())
		return
	}
	books, err := s.opts.DB.ListBooksWithProgress(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]bookView, 0, len(books))
	for _, b := range books {
		views = append(views, bookView{
			ID: b.ID, SeriesID: b.SeriesID, Title: b.Title, Volume: b.Volume,
			Format: b.Format, PageCount: b.PageCount, PDFMode: b.PDFMode,
			Page: b.Page, Percent: b.Percent, Read: isRead(b.Percent), AddedAt: b.AddedAt,
			Cover: coverURL(b.ID),
		})
	}
	writeJSON(w, map[string]any{
		"series": map[string]any{
			"id": series.ID, "library_id": series.LibraryID,
			"title": series.Title, "writer": series.Writer,
			"favorite": series.Favorite,
		},
		"books": views,
	})
}

// isRead 统一「读完」的判定口径：进度到了 99% 以上就算这一卷读完了。
func isRead(percent float64) bool {
	return percent >= 0.99
}

// handleBookDetail 返回单卷信息与进度。
func (s *Server) handleBookDetail(w http.ResponseWriter, r *http.Request) {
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
	page, percent := 0, 0.0
	if p, err := s.opts.DB.GetProgress(r.Context(), id); err == nil {
		page, percent = p.Page, p.Percent
	} else if !errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, bookView{
		ID: book.ID, SeriesID: book.SeriesID, Title: book.Title, Volume: book.Volume,
		Format: book.Format, PageCount: book.PageCount, PDFMode: book.PDFMode,
		Page: page, Percent: percent, Read: isRead(percent), AddedAt: book.AddedAt,
		Cover: coverURL(book.ID), Direction: s.bookDirection(r, book.ID),
		Mode: s.bookMode(r, book.ID),
	})
}

// handleBookCover 输出封面图；首次请求时抽取并缓存。
func (s *Server) handleBookCover(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil || s.opts.Covers == nil {
		writeError(w, http.StatusServiceUnavailable, "封面服务未启用")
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
	path, contentType, err := s.opts.Covers.Get(r.Context(), *book)
	if err != nil {
		if errors.Is(err, cover.ErrNoCover) {
			writeError(w, http.StatusNotFound, "暂无封面")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, path)
}

package store

import "time"

// Library 是用户授权的一个漫画根目录。
type Library struct {
	ID         int64
	Name       string
	RootPath   string
	CreatedAt  time.Time
	LastScanAt *time.Time
}

// Series 是一部作品，聚合多个卷。
type Series struct {
	ID          int64
	LibraryID   int64
	Title       string
	SortTitle   string
	Writer      string
	CoverBookID *int64
	Favorite    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Book 是系列下的一卷。
type Book struct {
	ID        int64
	SeriesID  int64
	Path      string
	Title     string
	Volume    string
	Size      int64
	Mtime     int64
	Format    string
	PageCount int
	PDFMode   string
	AddedAt   time.Time
}

// Page 是 book_page 表的一行，记录某页在容器内的位置。
type Page struct {
	BookID int64
	PageNo int
	Offset int64
	Size   int64
	Width  int
	Height int
	Type   string
}

// Progress 是某本书的阅读进度。
type Progress struct {
	BookID    int64
	Page      int
	Percent   float64
	UpdatedAt time.Time
}

// Bookmark 是书签。
type Bookmark struct {
	ID        int64
	BookID    int64
	Page      int
	Note      string
	CreatedAt time.Time
}

// ScanFailure 是一次扫描中处理失败的文件。
type ScanFailure struct {
	Path      string
	Reason    string
	CreatedAt time.Time
}

// ScanJob 是一次扫描任务。
type ScanJob struct {
	ID         int64
	LibraryID  int64
	Status     string
	Total      int
	Done       int
	Current    string
	Error      string
	StartedAt  time.Time
	FinishedAt *time.Time
}

// 扫描任务状态取值。
const (
	ScanStatusRunning  = "running"
	ScanStatusDone     = "done"
	ScanStatusFailed   = "failed"
	ScanStatusCanceled = "canceled"
)

// 阅读方向等默认设置项。
const (
	SettingReadingDirection = "reading_direction"
	SettingCacheLimitMB     = "cache_limit_mb"
	SettingDailyScan        = "daily_scan"
)

// ContinueReading 是「继续阅读」区域的一行，携带书名与封面信息。
type ContinueReading struct {
	BookID      int64
	BookTitle   string
	SeriesID    int64
	SeriesTitle string
	Page        int
	Percent     float64
	UpdatedAt   time.Time
}

// Package scanner 扫描库根目录，把漫画文件登记为「系列 → 卷」。
//
// 设计要点（需求 4.3）：
//   - 增量：以路径 + 大小 + 修改时间判断，未变化直接跳过；
//   - 只读：仅 Stat 与遍历，不写原始目录；
//   - 单线程遍历：HDD 上一次读完，避免随机寻道；
//   - 忽略系统垃圾文件与隐藏文件。
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/archive"
	"gitee.com/bujianjiurongyan/rypic/internal/comicinfo"
	"gitee.com/bujianjiurongyan/rypic/internal/naming"
	"gitee.com/bujianjiurongyan/rypic/internal/pdf"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

var (
	// ErrScanning 表示该库已有扫描在进行。
	ErrScanning = errors.New("scanner: 该库正在扫描")
)

// containerFormats 是压缩包/文档容器扩展名到格式名的映射。
//
// 只登记真正能读的容器：CBR/RAR、CB7/7z、EPUB 没有对应实现，
// 登记进去只会在书架上留下点开就报「暂不支持」的条目，因此不识别。
var containerFormats = map[string]string{
	".pdf": "pdf",
	".cbz": "cbz",
	".zip": "zip",
}

// supportedFormats 是阅读器能正常打开的卷格式，用于清理历史误登记的卷。
var supportedFormats = []string{"pdf", "cbz", "zip", "images"}

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true,
	".gif": true, ".bmp": true, ".avif": true,
}

// skipDirs 是需要整目录跳过的系统垃圾目录。
var skipDirs = map[string]bool{
	"__MACOSX": true, "@eaDir": true, "#recycle": true, ".git": true,
	"$RECYCLE.BIN": true, "System Volume Information": true,
}

// skipFiles 是需要忽略的系统垃圾文件。
var skipFiles = map[string]bool{
	".ds_store": true, "thumbs.db": true, "desktop.ini": true,
}

// Options 控制扫描行为。
type Options struct {
	// Progress 在每处理若干项后回调，用于前端展示进度。
	Progress func(done, total int, current string)
}

// Result 是一次扫描的统计。
type Result struct {
	JobID   int64
	Total   int
	Added   int
	Updated int
	Skipped int
	Removed int
	Failed  int
	Errors  []string
}

// Scanner 串行执行扫描任务，并保证同一个库不会被并发扫描。
type Scanner struct {
	st      *store.Store
	mu      sync.Mutex
	running map[int64]bool
	cancels map[int64]context.CancelFunc
}

// New 创建扫描器。
func New(st *store.Store) *Scanner {
	return &Scanner{
		st:      st,
		running: make(map[int64]bool),
		cancels: make(map[int64]context.CancelFunc),
	}
}

// item 是待处理的一卷（一个容器文件或一个散图目录）。
type item struct {
	path      string
	isDir     bool
	format    string
	size      int64
	mtime     int64
	pageCount int
	info      naming.Info
	seriesDir string // 用于归组的父目录，空表示文件位于库根
}

// Scan 扫描指定库。返回后 job 已落库为 done 或 failed。
func (s *Scanner) Scan(ctx context.Context, libraryID int64, opt Options) (*Result, error) {
	lib, err := s.st.GetLibrary(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	if !s.begin(libraryID) {
		return nil, ErrScanning
	}
	defer s.end(libraryID)

	// 单独的可取消 context：调用 Cancel 即可让扫描在下一项处停下。
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.setCancel(libraryID, cancel)

	job, err := s.st.CreateScanJob(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	res := &Result{JobID: job.ID}

	finish := func(status, errMsg string) {
		now := time.Now()
		job.Status = status
		job.Error = errMsg
		job.Total = res.Total
		job.Done = res.Total
		job.FinishedAt = &now
		_ = s.st.UpdateScanJob(context.WithoutCancel(ctx), *job)
	}

	items, walkErrs := collect(lib.RootPath)
	res.Total = len(items)
	failures := make([]store.ScanFailure, 0, 8)
	for _, e := range walkErrs {
		res.Failed++
		if len(res.Errors) < 50 {
			res.Errors = append(res.Errors, e)
		}
		failures = addFailure(failures, e)
	}
	job.Total = res.Total
	job.Status = store.ScanStatusRunning
	if err := s.st.UpdateScanJob(ctx, *job); err != nil {
		return res, err
	}

	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		seen[it.path] = struct{}{}
	}

	for i, it := range items {
		if err := ctx.Err(); err != nil {
			finish(store.ScanStatusCanceled, "用户取消")
			return res, err
		}
		if err := s.process(ctx, lib.ID, lib.RootPath, it, res); err != nil {
			res.Failed++
			if len(res.Errors) < 50 {
				res.Errors = append(res.Errors, it.path+": "+err.Error())
			}
			failures = addFailure(failures, it.path+": "+err.Error())
		}
		// 每 20 项刷一次进度，减少 SQLite 写入。
		if (i+1)%20 == 0 || i+1 == len(items) {
			job.Done = i + 1
			job.Current = it.path
			_ = s.st.UpdateScanJob(context.WithoutCancel(ctx), *job)
			if opt.Progress != nil {
				opt.Progress(i+1, len(items), it.path)
			}
		}
	}

	// 下架已从磁盘消失的卷（删除文件后书架不该留着点不开的条目）。
	if removed, perr := s.prune(ctx, lib.ID, lib.RootPath, seen); perr != nil {
		res.Errors = append(res.Errors, perr.Error())
	} else {
		res.Removed = removed
	}

	// 旧版本把 CBR/RAR/7z/EPUB 等没有实现的容器也登记成了卷，点开必然失败。
	// 这些文件还在磁盘上，prune 的「文件缺失」判断不会命中，按格式单独下架。
	if n, derr := s.st.DeleteUnsupportedBooks(ctx, lib.ID, supportedFormats); derr != nil {
		res.Errors = append(res.Errors, derr.Error())
	} else {
		res.Removed += n
	}

	// 元数据改名会把卷移到别的系列，留下空系列（书架会显示 0 卷），顺手清掉。
	if _, err := s.st.DeleteEmptySeries(ctx, lib.ID); err != nil {
		res.Errors = append(res.Errors, err.Error())
	}

	status := store.ScanStatusDone
	errMsg := ""
	if res.Failed > 0 {
		errMsg = fmt.Sprintf("%d 项处理失败", res.Failed)
	}
	if res.Removed > 0 {
		if errMsg != "" {
			errMsg += "；"
		}
		errMsg += fmt.Sprintf("下架 %d 本", res.Removed)
	}
	// 失败清单每次扫描整批替换；取消的扫描在更早处返回，不会清空上一轮结果。
	if ferr := s.st.ReplaceScanFailures(ctx, lib.ID, failures); ferr != nil {
		res.Errors = append(res.Errors, ferr.Error())
	}
	finish(status, errMsg)
	_ = s.st.TouchLibraryScanned(context.WithoutCancel(ctx), lib.ID, time.Now())
	return res, nil
}

// process 处理单项：判断变化、读元数据、归组、写系列与卷。
//
// 先做「是否有变化」判断：读取 ComicInfo.xml 要打开压缩包，
// 已入库且未变化的卷不该每轮都付这个成本。
func (s *Scanner) process(ctx context.Context, libraryID int64, root string, it item, res *Result) error {
	existing, err := s.st.GetBookByPath(ctx, it.path)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	// 页数或类型为空说明上次没有解析成功（或旧版本判定有误），本轮需要重新探测。
	isPDF := it.format == "pdf"
	isArchive := it.format == "cbz" || it.format == "zip"
	needsParse := existing == nil
	if !needsParse {
		switch {
		case isPDF:
			needsParse = existing.PageCount == 0 || existing.PDFMode == ""
		case isArchive:
			needsParse = existing.PageCount == 0
		}
	}
	unchanged := existing != nil && existing.Size == it.size && existing.Mtime == it.mtime
	if it.format == "images" {
		// 散图目录的「页数」来自图片计数，内容变化时目录 mtime 未必可靠，一并比较。
		unchanged = unchanged && existing.PageCount == it.pageCount
	}
	if unchanged && !needsParse {
		res.Skipped++
		return nil
	}

	// ComicInfo.xml 只在真正要处理这一卷时读取；没有这个文件属正常情况。
	comic, comicErr := comicinfo.Load(it.path, it.format)
	if errors.Is(comicErr, comicinfo.ErrNotFound) {
		comicErr = nil
	}
	if comicErr != nil {
		comic = comicinfo.Info{}
	}
	// PDF 旁边那份 ComicInfo.xml 是同目录多卷共享的，卷号/标题不能套到每一本上。
	if isPDF {
		comic.Volume, comic.Number, comic.Title = "", "", ""
	}

	seriesTitle, writer := it.info.Title, it.info.Author
	if it.seriesDir != "" {
		si := naming.Parse(it.seriesDir)
		seriesTitle, writer = si.Title, si.Author
	}
	// 内嵌元数据比文件名/目录名可靠，优先采用。
	if comic.Series != "" {
		seriesTitle = comic.Series
	}
	if comic.Writer != "" {
		writer = comic.Writer
	}
	if seriesTitle == "" {
		seriesTitle = filepath.Base(it.path)
	}

	series, err := s.st.UpsertSeries(ctx, libraryID, seriesTitle, naming.Normalize(seriesTitle), writer)
	if err != nil {
		return err
	}

	pageCount := it.pageCount
	pdfMode := ""
	var parseErr error
	switch {
	case isPDF:
		ictx, cancel := context.WithTimeout(ctx, 20*time.Second)
		info, perr := pdf.Inspect(ictx, it.path)
		cancel()
		if perr != nil {
			// 解析失败仍然登记该卷，避免整本书从书架消失（需求 FR-25）。
			parseErr = fmt.Errorf("解析 PDF 失败: %w", perr)
		} else {
			pageCount = info.Pages
			pdfMode = string(info.Mode)
		}
	case isArchive:
		n, aerr := archive.Count(it.path)
		if aerr != nil {
			parseErr = fmt.Errorf("读取压缩包失败: %w", aerr)
		} else {
			pageCount = n
		}
	}

	title := it.info.Title
	if comic.Title != "" {
		title = comic.Title
	}
	volume := it.info.Volume
	if comic.Volume != "" {
		volume = comic.Volume
	} else if comic.Number != "" {
		volume = comic.Number
	}

	book := store.Book{
		SeriesID:  series.ID,
		Path:      it.path,
		Title:     title,
		Volume:    volume,
		Size:      it.size,
		Mtime:     it.mtime,
		Format:    it.format,
		PageCount: pageCount,
		PDFMode:   pdfMode,
	}
	if _, err := s.st.UpsertBook(ctx, book); err != nil {
		return err
	}
	if existing == nil {
		res.Added++
	} else {
		res.Updated++
	}
	return errors.Join(parseErr, comicErr)
}

// maxFailureRows 限制每次扫描落库的失败条数，防止异常目录树写爆数据库。
const maxFailureRows = 500

// addFailure 把「路径: 原因」形式的问题拆成结构化记录。
func addFailure(list []store.ScanFailure, entry string) []store.ScanFailure {
	if len(list) >= maxFailureRows {
		return list
	}
	path, reason, ok := strings.Cut(entry, ": ")
	if !ok {
		path, reason = entry, "处理失败"
	}
	return append(list, store.ScanFailure{Path: path, Reason: reason})
}

// prune 下架文件已不存在的卷。
//
// 安全前提：只有「本次没扫到」且「磁盘上确实不存在」的卷才会被删。
// 若整库缺失比例异常（存储未挂载、权限丢失），跳过本次下架并报错，
// 避免把数据库清空。
func (s *Scanner) prune(ctx context.Context, libraryID int64, root string, seen map[string]struct{}) (int, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return 0, fmt.Errorf("库根目录不可访问，已跳过下架：%s", root)
	}

	refs, err := s.st.ListBookRefs(ctx, libraryID)
	if err != nil {
		return 0, err
	}

	var missing []int64
	for _, ref := range refs {
		if _, ok := seen[ref.Path]; ok {
			continue
		}
		if _, statErr := os.Stat(ref.Path); statErr == nil || !os.IsNotExist(statErr) {
			continue
		}
		missing = append(missing, ref.ID)
	}
	if len(missing) == 0 {
		return 0, nil
	}
	// 一次消失超过 30% 且数量较多时，更可能是存储没挂上，而不是用户删了书。
	if len(missing) > 20 && len(missing)*10 > len(refs)*3 {
		return 0, fmt.Errorf("检测到 %d/%d 本书文件缺失，疑似存储未就绪，已跳过下架", len(missing), len(refs))
	}

	deleted, err := s.st.DeleteBooks(ctx, missing)
	if err != nil {
		return 0, err
	}
	if _, err := s.st.DeleteEmptySeries(ctx, libraryID); err != nil {
		return deleted, err
	}
	return deleted, nil
}

func (s *Scanner) begin(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return false
	}
	s.running[id] = true
	return true
}

func (s *Scanner) end(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, id)
	delete(s.cancels, id)
}

func (s *Scanner) setCancel(id int64, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancels[id] = cancel
}

// Cancel 取消该库正在进行的扫描，返回是否真的取消了。
func (s *Scanner) Cancel(libraryID int64) bool {
	s.mu.Lock()
	cancel, ok := s.cancels[libraryID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// Running 返回该库是否有扫描正在进行。
func (s *Scanner) Running(libraryID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[libraryID]
}

// collect 遍历库根目录，返回待处理项与遍历错误。
// 散图目录按「一目录一卷」聚合，目录内图片数作为页数初值。
func collect(root string) ([]item, []string) {
	var items []item
	var errs []string

	imageCounts := make(map[string]int)
	dirMod := make(map[string]fs.FileInfo)
	hasContainer := make(map[string]bool)

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, path+": "+err.Error())
			if d != nil && d.IsDir() && path != root {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != root {
				if skipDirs[name] || strings.HasPrefix(name, ".") {
					return fs.SkipDir
				}
			}
			return nil
		}

		lower := strings.ToLower(name)
		if skipFiles[lower] || strings.HasPrefix(name, ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		dir := filepath.Dir(path)

		if format, ok := containerFormats[ext]; ok {
			info, statErr := d.Info()
			if statErr != nil {
				errs = append(errs, path+": "+statErr.Error())
				return nil
			}
			hasContainer[dir] = true
			items = append(items, item{
				path:      path,
				format:    format,
				size:      info.Size(),
				mtime:     info.ModTime().Unix(),
				info:      naming.Parse(name),
				seriesDir: seriesOf(dir, root),
			})
			return nil
		}

		if imageExts[ext] {
			imageCounts[dir]++
			if dirMod[dir] == nil {
				if info, statErr := os.Stat(dir); statErr == nil {
					dirMod[dir] = info
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, walkErr.Error())
	}

	for dir, count := range imageCounts {
		// 目录内已有压缩包/PDF 时，图片视为该容器的内容，不再单独成卷。
		if hasContainer[dir] || dir == root {
			continue
		}
		var size, mtime int64
		if info := dirMod[dir]; info != nil {
			mtime = info.ModTime().Unix()
		}
		items = append(items, item{
			path:      dir,
			isDir:     true,
			format:    "images",
			size:      size,
			mtime:     mtime,
			pageCount: count,
			info:      naming.Parse(filepath.Base(dir)),
			seriesDir: seriesOf(filepath.Dir(dir), root),
		})
	}
	return items, errs
}

// seriesOf 决定归组目录：父目录优先，库根下的文件/目录各自成系列。
func seriesOf(dir, root string) string {
	if dir == root || dir == "." {
		return ""
	}
	return filepath.Base(dir)
}

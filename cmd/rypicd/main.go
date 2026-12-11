package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/cache"
	"gitee.com/bujianjiurongyan/rypic/internal/cover"
	"gitee.com/bujianjiurongyan/rypic/internal/library"
	"gitee.com/bujianjiurongyan/rypic/internal/pages"
	"gitee.com/bujianjiurongyan/rypic/internal/scanner"
	"gitee.com/bujianjiurongyan/rypic/internal/server"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

var version = "0.1.0"

func main() {
	var (
		addr   = flag.String("addr", os.Getenv("RYPIC_ADDR"), "可选的 TCP 监听地址，仅用于本机调试，例如 127.0.0.1:18081")
		socket = flag.String("socket", "", "Unix Socket 路径，默认 $TRIM_APPDEST/rypic.sock")
	)
	flag.Parse()

	appDest := os.Getenv("TRIM_APPDEST")
	dataDir := os.Getenv("TRIM_PKGVAR")
	if dataDir == "" {
		dataDir = "data"
	}
	if *socket == "" {
		if appDest != "" {
			*socket = filepath.Join(appDest, "rypic.sock")
		} else {
			*socket = "rypic.sock"
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		log.Fatalf("创建数据目录失败: %v", err)
	}

	db, err := store.OpenInDataDir(dataDir)
	if err != nil {
		log.Fatalf("初始化数据库失败: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Printf("关闭数据库失败: %v", err)
		}
	}()
	// 上次进程被强杀时任务会停在 running，启动时统一标记为中断。
	if n, err := db.MarkInterruptedScans(context.Background()); err != nil {
		log.Printf("清理中断扫描任务失败: %v", err)
	} else if n > 0 {
		log.Printf("已标记 %d 个中断的扫描任务", n)
	}
	log.Printf("数据库就绪: %s", db.Path())

	authorized := library.ParseAuthorized(os.Getenv(library.EnvAuthorizedPaths))
	log.Printf("授权目录 %d 个: %v", len(authorized), authorized)
	libs := library.New(db, authorized)
	covers, err := cover.New(filepath.Join(dataDir, "cache", "covers"))
	if err != nil {
		log.Fatalf("初始化封面缓存失败: %v", err)
	}
	pageCache, err := pages.New(filepath.Join(dataDir, "cache", "pages"))
	if err != nil {
		log.Fatalf("初始化页缓存失败: %v", err)
	}

	// 缓存只增不减会吃满硬盘，这里按 LRU 控制在 512MB 以内。
	cacheMgr := cache.New([]string{
		filepath.Join(dataDir, "cache", "covers"),
		filepath.Join(dataDir, "cache", "pages"),
	}, cache.DefaultLimitBytes)
	cacheCtx, stopCache := context.WithCancel(context.Background())
	defer stopCache()
	go cacheMgr.Run(cacheCtx)

	srv := &http.Server{
		Handler: server.New(version, server.Options{
			DataDir:    dataDir,
			SocketPath: *socket,
			DB:         db,
			Libraries:  libs,
			Scanner:    scanner.New(db),
			Covers:     covers,
			Pages:      pageCache,
			Cache:      cacheMgr,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)

	if *addr != "" {
		// 本地调试入口，不对外暴露，也不写进 manifest。
		tcpListener, err := net.Listen("tcp", *addr)
		if err != nil {
			log.Fatalf("监听 TCP 失败: %v", err)
		}
		log.Printf("调试模式监听 http://%s", *addr)
		go func() {
			if err := srv.Serve(tcpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	_ = os.Remove(*socket)
	listener, err := net.Listen("unix", *socket)
	if err != nil {
		log.Fatalf("监听 Unix Socket 失败: %v", err)
	}
	// 网关进程身份尚未在真机确认，先用宽松权限保证可连通，M0 真机验证后再收紧。
	if err := os.Chmod(*socket, 0o666); err != nil {
		log.Printf("设置 socket 权限失败: %v", err)
	}
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	log.Printf("容颜漫库 %s 已启动，socket=%s", version, *socket)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		log.Printf("服务异常退出: %v", err)
	case sig := <-stop:
		log.Printf("收到信号 %s，正在退出", sig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	_ = os.Remove(*socket)
}

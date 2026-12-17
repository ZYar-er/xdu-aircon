package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
	"github.com/ZYar-er/xdu-aircon/internal/config"
	"github.com/ZYar-er/xdu-aircon/internal/qr"
	"github.com/ZYar-er/xdu-aircon/internal/scheduler"
	"github.com/ZYar-er/xdu-aircon/internal/web"
)

var (
	version = "dev"
	commit  = "none"
)

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envIntOrDefault(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func main() {
	listenAddr := flag.String("listen", envOrDefault("AIRCON_LISTEN", ":8080"), "HTTP listen address")
	dataDir := flag.String("data", envOrDefault("AIRCON_DATA_DIR", "./data"), "Directory to persist config.json")
	defaultTZ := flag.String("tz", envOrDefault("AIRCON_TZ", config.DefaultTimezone), "Default timezone when config.json is initialized")
	startupGraceSec := flag.Int("startup-grace", envIntOrDefault("AIRCON_STARTUP_GRACE_SEC", 20), "Seconds to wait for NTP stabilization after startup (<=0 disables)")
	resetPW := flag.Bool("reset-password", false, "Clear web access password in config.json and exit")
	showVer := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	edition := "lite"
	if qr.Supported() {
		edition = "full"
	}
	if *showVer {
		fmt.Printf("xdu-aircon %s (%s, %s)\n", version, edition, commit)
		return
	}

	store, err := config.OpenStore(*dataDir, *defaultTZ)
	if err != nil {
		log.Fatalf("初始化配置失败: %v", err)
	}

	if *resetPW {
		if err := store.SetPassword(""); err != nil {
			log.Fatalf("重置密码失败: %v", err)
		}
		log.Printf("已清除 %s 中的访问密码，现已恢复免密访问", store.Path())
		return
	}

	svc := aircon.NewService(aircon.NewClient())
	sched := scheduler.New(store, svc)
	sched.SetStartupGrace(time.Duration(*startupGraceSec) * time.Second)
	srv := web.NewServer(store, svc, sched, version, commit)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go sched.Run(ctx)

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("xdu-aircon %s (%s) listening on %s (data: %s)", version, edition, *listenAddr, store.Path())
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			log.Fatalf("HTTP 服务异常退出: %v", err)
		}
	case <-ctx.Done():
		log.Println("收到退出信号，正在优雅关闭...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		sched.WaitIdle()
	}
}

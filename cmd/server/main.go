package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"lumistem/compiler-services/internal/config"
	"lumistem/compiler-services/internal/events"
	"lumistem/compiler-services/internal/handler"
	"lumistem/compiler-services/internal/job"
	"lumistem/compiler-services/internal/logs"
	"lumistem/compiler-services/internal/serial"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		logs.Fatal("Load config: %v", err)
	}
	if err := logs.EnableFile(cfg.LogFile); err != nil {
		logs.Error("Open log file %s: %v", cfg.LogFile, err)
	}

	jm := job.NewManager(cfg.WorkspaceDir)
	hub := events.NewHub()

	if err := ensureDir(cfg.WorkspaceDir); err != nil {
		logs.Fatal("Create workspace: %v", err)
	}
	if err := ensureDir(cfg.ArduinoDataDir); err != nil {
		logs.Fatal("Create Arduino data directory: %v", err)
	}

	addr := fmt.Sprintf(":%s", cfg.Port)
	if cfg.Mode.IsLocal() {
		addr = config.LocalAddr
	}

	var serverHandler http.Handler = newRouter(cfg, jm, hub)
	if cfg.Mode.IsLocal() {
		serverHandler = cors(serverHandler)
	}

	if !cfg.Mode.IsLocal() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), cfg.CoreInstallTimeout)
			defer cancel()
			if _, err := bootstrapArduino(ctx, cfg, nil); err != nil {
				logs.Error("Initialize Arduino tools: %v", err)
			}
		}()
		logs.Info("Listening on %s (mode=%s)", addr, cfg.Mode)
		if err := http.ListenAndServe(addr, serverHandler); err != nil {
			logs.Fatal("Server stopped: %v", err)
		}
		return
	}

	runLocal(cfg, addr, serverHandler)
}

func runLocal(cfg *config.Config, addr string, serverHandler http.Handler) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		if isRunningInstance() {
			logs.Info("Another instance is already running; opening %s", config.WebAppURL)
			if err := openBrowser(config.WebAppURL); err != nil {
				logs.Error("Open browser: %v", err)
			}
			return
		}
		logs.Fatal("Listen %s: %v", addr, err)
	}

	server := &http.Server{Handler: serverHandler}
	tray := newTrayController(config.WebAppURL)
	tray.show()

	bootstrapCtx, cancelBootstrap := context.WithCancel(context.Background())
	defer cancelBootstrap()

	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logs.Error("Server stopped: %v", err)
			tray.notify("LumiSTEM Compiler", "Máy chủ cục bộ gặp lỗi và đã dừng.")
			tray.remove()
		}
	}()

	go func() {
		tray.setStatus("Đang kiểm tra Arduino...")
		ctx, cancel := context.WithTimeout(bootstrapCtx, cfg.CoreInstallTimeout)
		defer cancel()
		installed, err := bootstrapArduino(ctx, cfg, tray.setStatus)
		if bootstrapCtx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			logs.Error("Initialize Arduino tools: %v", err)
			tray.setStatus("Arduino lỗi — xem log")
			tray.notify("LumiSTEM Compiler", "Không thể tự cài đặt Arduino. Xem tệp log để biết chi tiết.")
		case len(installed) > 0:
			logs.Info("Installed Arduino components: %s", strings.Join(installed, ", "))
			tray.setStatus("Arduino sẵn sàng")
			tray.notify("LumiSTEM Compiler", "Đã cài đặt: "+strings.Join(installed, ", "))
		default:
			tray.setStatus("Arduino sẵn sàng")
		}
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		<-signals
		tray.remove()
	}()

	logs.Info("Listening on %s (mode=%s)", addr, cfg.Mode)
	if err := tray.run(); err != nil {
		logs.Error("System tray stopped: %v", err)
	}
	cancelBootstrap()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logs.Error("Server shutdown: %v", err)
	}
	logs.Info("Stopped")
}

func isRunningInstance() bool {
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + config.LocalAddr + "/api/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var health struct {
		Service string `json:"service"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health); err != nil {
		return false
	}
	return health.Service == "lumistem-compiler"
}

func newRouter(cfg *config.Config, jm *job.Manager, hub *events.Hub) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/jobs/compile", handler.NewCompileHandler(cfg, jm))
	mux.HandleFunc("GET /api/jobs/{jobID}/artifact", handler.NewDownloadArtifactHandler(cfg, jm))
	mux.HandleFunc("DELETE /api/jobs/{jobID}/workspace", handler.NewDeleteWorkspaceHandler(cfg, jm))
	mux.HandleFunc("GET /api/libs", handler.NewListLibrariesHandler(cfg))

	mux.HandleFunc("/compile/", events.NewCompileHandler(cfg, hub, jm))

	mux.HandleFunc("GET /api/health", handler.NewHealthHandler(cfg))
	if cfg.Mode.IsLocal() {
		handler.RegisterToolsRoutes(mux, cfg)
		sm := serial.NewManager(cfg.ArduinoCLIPath, cfg.ArduinoConfigFile)

		mux.HandleFunc("GET /api/ports", handler.NewListPortsHandler(cfg))
		mux.HandleFunc("POST /api/libs/install", handler.NewInstallLibraryHandler(cfg))
		mux.HandleFunc("POST /api/libs/install-zip", handler.NewInstallLibraryZipHandler(cfg))
		mux.HandleFunc("DELETE /api/libs/{name}", handler.NewUninstallLibraryHandler(cfg))

		mux.HandleFunc("POST /api/serial/open", handler.NewOpenSerialHandler(sm))
		mux.HandleFunc("POST /api/serial/{sessionID}/write", handler.NewWriteSerialHandler(sm))
		mux.HandleFunc("DELETE /api/serial/{sessionID}", handler.NewCloseSerialHandler(sm))
		mux.HandleFunc("GET /serial/{sessionID}/read", handler.NewReadSerialHandler(sm))

		mux.HandleFunc("/flash/", events.NewFlashHandler(cfg, hub, jm))
	}

	return mux
}

func ensureDir(path string) error {
	return os.MkdirAll(path, 0o755)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && !allowedOrigin(origin) {
			http.Error(w, "Origin not allowed. Check COMPILER_ALLOWED_ORIGINS.", http.StatusForbidden)
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set(
			"Access-Control-Allow-Headers",
			"Content-Type, Authorization, X-Api-Key",
		)

		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			w.Header().Set("Access-Control-Allow-Private-Network", "true")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func allowedOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	if parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "::1" {
		return true
	}
	for _, value := range strings.Split(allowedOriginsList(), ",") {
		if strings.TrimRight(strings.TrimSpace(value), "/") == origin {
			return true
		}
	}
	return false
}

func allowedOriginsList() string {
	allowed := os.Getenv("COMPILER_ALLOWED_ORIGINS")
	if allowed == "" {
		allowed = "https://blockly.lumistem.org"
	}
	return allowed
}

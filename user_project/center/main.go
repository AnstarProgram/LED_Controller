package main

// =============================================================================
//  NYBanner Control — пульт управления сервером.
//
//  Второе приложение рядом с NYBanner_Server.exe. Позволяет:
//   * запустить и остановить сервер;
//   * открыть панель управления в браузере;
//   * видеть, работает ли сервер и на каком порту;
//   * посмотреть локальный адрес для подключения с телефона;
//   * сменить порт;
//   * открыть папку с данными.
//
//  Сборка:
//     GOOS=windows GOARCH=amd64 go build -ldflags "-s -w -H=windowsgui" \
//       -o NYBanner_Control.exe .
// =============================================================================

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	appVersion  = "3.1"
	defaultPort = 8080
	serverExe   = "NYBanner_Server.exe"
)

type ProcState struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	port    int
	exeDir  string
	started time.Time
}

var st = &ProcState{port: defaultPort}

// ---------------------------------------------------------------- процессы --
func (s *ProcState) serverPath() string {
	return filepath.Join(s.exeDir, serverExe)
}

func (s *ProcState) running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil && s.cmd.Process != nil
}

func (s *ProcState) start(port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cmd != nil && s.cmd.Process != nil {
		return fmt.Errorf("сервер уже запущен")
	}

	exe := s.serverPath()
	if _, err := os.Stat(exe); err != nil {
		return fmt.Errorf("не найден %s рядом с пультом", serverExe)
	}

	cmd := exec.Command(exe, strconv.Itoa(port))
	cmd.Dir = s.exeDir

	// окно сервера не показываем: он пишет в data/ и работает в фоне
	hideWindow(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("не удалось запустить: %v", err)
	}

	s.cmd = cmd
	s.port = port
	s.started = time.Now()

	// ждём, пока порт откроется
	go func() {
		for i := 0; i < 40; i++ {
			time.Sleep(250 * time.Millisecond)
			if portOpen("127.0.0.1", port) {
				log.Printf("сервер поднялся на порту %d", port)
				return
			}
		}
		log.Printf("сервер не ответил на порту %d", port)
	}()

	log.Printf("запуск %s %d", serverExe, port)
	return nil
}

func (s *ProcState) stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cmd == nil || s.cmd.Process == nil {
		return fmt.Errorf("сервер не запущен")
	}

	pid := s.cmd.Process.Pid
	if err := s.cmd.Process.Kill(); err != nil {
		return fmt.Errorf("не удалось остановить: %v", err)
	}
	s.cmd = nil
	log.Printf("сервер остановлен (pid %d)", pid)
	return nil
}

func (s *ProcState) info() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()

	running := s.cmd != nil && s.cmd.Process != nil
	uptime := 0
	if running && !s.started.IsZero() {
		uptime = int(time.Since(s.started).Seconds())
	}

	pid := 0
	if running && s.cmd.Process != nil {
		pid = s.cmd.Process.Pid
	}

	return map[string]any{
		"running":   running,
		"port":      s.port,
		"pid":       pid,
		"uptime":    uptime,
		"reachable": portOpen("127.0.0.1", s.port),
		"localIP":   localIP(),
		"dataDir":   filepath.Join(s.exeDir, "data"),
		"version":   appVersion,
	}
}

// ---------------------------------------------------------------- утилиты ----
func portOpen(host string, port int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 400*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func localIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "127.0.0.1"
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() {
			if ipn.IP.To4() != nil {
				return ipn.IP.String()
			}
		}
	}
	return "127.0.0.1"
}

// ---------------------------------------------------------------- HTTP -------
func writeJSONR(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func main() {
	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	st.exeDir = exeDir

	port := 8090
	if len(os.Args) > 1 {
		if p, err := strconv.Atoi(os.Args[1]); err == nil {
			port = p
		}
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSONR(w, 200, st.info())
	})

	mux.HandleFunc("/api/start", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Port int `json:"port"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		p := in.Port
		if p <= 0 || p > 65535 {
			p = defaultPort
		}
		if err := st.start(p); err != nil {
			writeJSONR(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSONR(w, 200, map[string]any{"ok": true, "port": p})
	})

	mux.HandleFunc("/api/stop", func(w http.ResponseWriter, r *http.Request) {
		if err := st.stop(); err != nil {
			writeJSONR(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSONR(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/open", func(w http.ResponseWriter, r *http.Request) {
		info := st.info()
		url := fmt.Sprintf("http://127.0.0.1:%d/", info["port"])
		openURL(url)
		writeJSONR(w, 200, map[string]any{"ok": true, "url": url})
	})

	mux.HandleFunc("/api/openfolder", func(w http.ResponseWriter, r *http.Request) {
		dir := filepath.Join(st.exeDir, "data")
		os.MkdirAll(dir, 0o755)
		openFolder(dir)
		writeJSONR(w, 200, map[string]any{"ok": true, "path": dir})
	})

	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		writeJSONR(w, 200, map[string]any{"ok": true})
		go func() {
			time.Sleep(300 * time.Millisecond)
			// сервер не трогаем: он продолжает работать
			os.Exit(0)
		}()
	})

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))

	srv := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: mux}

	log.Printf("NYBanner Control %s", appVersion)
	log.Printf("Пульт: http://127.0.0.1:%d/", port)

	if !hasConsole() {
		go openURL(fmt.Sprintf("http://127.0.0.1:%d/", port))
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		srv.Close()
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		msg := fmt.Sprintf("Пульт не смог занять порт %d.\n\n%s\n\n"+
			"Запустите с другим портом: NYBanner_Control.exe 8091", port, err)
		log.Println(msg)
		showErrorBox("NYBanner Control", msg)
	}

	_ = runtime.GOOS
}

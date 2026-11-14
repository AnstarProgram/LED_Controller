package main

// =============================================================================
//  NYBanner Server 3.0 — сервер + панель управления LED-лентой на ESP32.
//
//  Собирается в один EXE без зависимостей:
//     go build -ldflags "-s -w" -o NYBanner_Server.exe
//
//  Что делает:
//   * аккаунты: SuperUser (полный доступ) и операторы (обычные права);
//   * PIN-код для входа (по умолчанию 2358, меняется в настройках);
//   * календарь задач: показ текста в заданное время и день недели;
//   * место для кода: расписание и тексты с подсветкой;
//   * автообнаружение лент по UDP и управление по HTTP;
//   * демо-режим, яркость, PIN самой ленты;
//   * загрузка обновлений прошивки по Wi-Fi (OTA) через ленту;
//   * страницы: управление, календарь, код, обновления, справка.
//
//  Файлы рядом с EXE в папке data/:
//     config.json  — аккаунты, PIN, настройки
//     devices.json — список лент
//     schedule.json— календарь задач
//     updates.json — каталог обновлений
//     audit.log    — журнал действий
// =============================================================================

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	appVersion     = "3.1"
	discoveryPort  = 8766
	defaultPIN     = "2358"
	defaultAdminU  = "SuperUser"
	defaultAdminP  = "ShoolLampAdmin"
	httpTimeoutSec = 5
)

// ---------------------------------------------------------------- структуры --
type Account struct {
	Username string `json:"username"`
	PassHash string `json:"pass_hash"`
	Role     string `json:"role"` // "super" | "operator"
	Created  string `json:"created"`
	LastSeen string `json:"last_seen,omitempty"`
}

type Config struct {
	PIN      string             `json:"pin"`
	Accounts map[string]Account `json:"accounts"`
	ServerID string             `json:"server_id"`
}

type Device struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	IP          string                 `json:"ip"`
	Pin         string                 `json:"pin"`
	Token       string                 `json:"token,omitempty"`
	PinRequired bool                   `json:"pin_required"`
	FW          string                 `json:"fw"`
	LastSeen    float64                `json:"last_seen"`
	LastJob     map[string]any         `json:"last_job,omitempty"`
	LastJobAt   string                 `json:"last_job_at,omitempty"`
	Status      map[string]interface{} `json:"status,omitempty"`
	Online      bool                   `json:"online"`
	Error       string                 `json:"error,omitempty"`
}

type JobItem struct {
	Text    string  `json:"text"`
	Effect  int     `json:"effect"`
	Speed   float64 `json:"speed_px_s"`
	PauseMs int     `json:"pause_ms"`
}

type ScheduleEntry struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	DeviceID  string   `json:"device_id"`
	Items     []JobItem `json:"items"`
	Enabled   bool     `json:"enabled"`
	Hour      int      `json:"hour"`
	Minute    int      `json:"minute"`
	Weekdays  []int    `json:"weekdays"` // 0=вс .. 6=сб
	Date      string   `json:"date,omitempty"`
	LastRun   string   `json:"last_run,omitempty"`
	Created   string   `json:"created"`
	CreatedBy string   `json:"created_by,omitempty"`
}

type Update struct {
	ID      string   `json:"id"`
	Version string   `json:"version"`
	Title   string   `json:"title"`
	Notes   string   `json:"notes"`
	URL     string   `json:"url"`
	Devices []string `json:"devices"`
	Date    string   `json:"date"`
	Author  string   `json:"author,omitempty"`
}

type Snippet struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Code    string `json:"code"`
	Created string `json:"created"`
	Author  string `json:"author,omitempty"`
}

// ------------------------------------------------------------------ хранилище -
type Store struct {
	mu        sync.RWMutex
	cfg       Config
	devices   map[string]*Device
	schedule  []ScheduleEntry
	updates   []Update
	snippets  []Snippet
	dataDir   string
	sessions  map[string]Session
	sessMu    sync.Mutex
}

type Session struct {
	Username string
	Role     string
	Expires  time.Time
}

func newStore(dir string) *Store {
	s := &Store{
		dataDir:  dir,
		devices:  map[string]*Device{},
		sessions: map[string]Session{},
	}
	os.MkdirAll(dir, 0o755)
	s.load()
	return s
}

func (s *Store) path(name string) string { return filepath.Join(s.dataDir, name) }

func (s *Store) load() {
	// config
	if b, err := os.ReadFile(s.path("config.json")); err == nil {
		json.Unmarshal(b, &s.cfg)
	}
	if s.cfg.Accounts == nil {
		s.cfg.Accounts = map[string]Account{}
	}
	if s.cfg.PIN == "" {
		s.cfg.PIN = defaultPIN
	}
	if s.cfg.ServerID == "" {
		s.cfg.ServerID = randomHex(6)
	}
	// начальный суперпользователь
	if _, ok := s.cfg.Accounts[defaultAdminU]; !ok {
		s.cfg.Accounts[defaultAdminU] = Account{
			Username: defaultAdminU,
			PassHash: hashPass(defaultAdminP),
			Role:     "super",
			Created:  nowStr(),
		}
	}

	if b, err := os.ReadFile(s.path("devices.json")); err == nil {
		var list []*Device
		json.Unmarshal(b, &list)
		for _, d := range list {
			s.devices[d.ID] = d
		}
	}
	if b, err := os.ReadFile(s.path("schedule.json")); err == nil {
		json.Unmarshal(b, &s.schedule)
	}
	if b, err := os.ReadFile(s.path("updates.json")); err == nil {
		json.Unmarshal(b, &s.updates)
	}
	if b, err := os.ReadFile(s.path("snippets.json")); err == nil {
		json.Unmarshal(b, &s.snippets)
	}
	s.saveLocked()
}

func (s *Store) saveLocked() {
	writeJSON(s.path("config.json"), s.cfg)

	list := make([]*Device, 0, len(s.devices))
	for _, d := range s.devices {
		list = append(list, d)
	}
	writeJSON(s.path("devices.json"), list)
	writeJSON(s.path("schedule.json"), s.schedule)
	writeJSON(s.path("updates.json"), s.updates)
	writeJSON(s.path("snippets.json"), s.snippets)
}

func writeJSON(p string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, p)
	}
}

func (s *Store) audit(user, action string) {
	line := fmt.Sprintf("%s\t%s\t%s\n", time.Now().Format("2006-01-02 15:04:05"), user, action)
	f, err := os.OpenFile(s.path("audit.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.WriteString(line)
		f.Close()
	}
}

// ------------------------------------------------------------------ утилиты ---
func nowStr() string { return time.Now().Format("02.01.2006 15:04") }

func hashPass(p string) string {
	s := sha256.Sum256([]byte("nybanner::" + p))
	return hex.EncodeToString(s[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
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

// ------------------------------------------------------------------- сессии ---
func (s *Store) newSession(username, role string) string {
	tok := randomHex(24)
	s.sessMu.Lock()
	s.sessions[tok] = Session{Username: username, Role: role, Expires: time.Now().Add(12 * time.Hour)}
	s.sessMu.Unlock()
	return tok
}

func (s *Store) session(tok string) (Session, bool) {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	sess, ok := s.sessions[tok]
	if !ok || time.Now().After(sess.Expires) {
		delete(s.sessions, tok)
		return Session{}, false
	}
	return sess, true
}

func (s *Store) dropSession(tok string) {
	s.sessMu.Lock()
	delete(s.sessions, tok)
	s.sessMu.Unlock()
}

func cookieToken(r *http.Request) string {
	c, err := r.Cookie("nyb_sid")
	if err != nil {
		return ""
	}
	return c.Value
}

// (s *Store) auth возвращает сессию и признак суперпользователя.
func (s *Store) auth(r *http.Request) (Session, bool) {
	sess, ok := s.session(cookieToken(r))
	if !ok {
		return Session{}, false
	}
	return sess, sess.Role == "super"
}

// ------------------------------------------------------------- HTTP-клиент ---
var httpClient = &http.Client{Timeout: httpTimeoutSec * time.Second}

func deviceRequest(ip, path, method string, body []byte, pin string) (int, []byte, error) {
	if !strings.HasPrefix(ip, "http") {
		ip = "http://" + ip
	}
	url := strings.TrimRight(ip, "/") + path

	var rdr io.Reader
	if body != nil {
		rdr = strings.NewReader(string(body))
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if pin != "" && pin != "0000" {
		req.Header.Set("X-Pin", pin)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("лента недоступна: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode == 403 {
		return resp.StatusCode, data, errors.New("неверный PIN-код ленты")
	}
	return resp.StatusCode, data, nil
}

func deviceStatus(d *Device) (map[string]interface{}, error) {
	code, data, err := deviceRequest(d.IP, "/api/status", "GET", nil, d.Pin)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, fmt.Errorf("лента ответила HTTP %d", code)
	}
	var st map[string]interface{}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, errors.New("некорректный ответ ленты")
	}
	return st, nil
}

func deviceCommand(d *Device, cmd string) (string, error) {
	code, data, err := deviceRequest(d.IP, "/api/command", "POST", []byte(cmd), d.Pin)
	if err != nil {
		return "", err
	}
	if code != 200 {
		return "", fmt.Errorf("лента ответила HTTP %d", code)
	}
	return strings.TrimSpace(string(data)), nil
}

func deviceJob(d *Device, items []JobItem) error {
	payload := map[string]any{"repeat": true, "items": items}
	body, _ := json.Marshal(payload)
	code, data, err := deviceRequest(d.IP, "/api/job", "POST", body, d.Pin)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("лента ответила HTTP %d: %s", code, string(data))
	}
	return nil
}

// ------------------------------------------------------------- UDP-поиск -----
type Found struct {
	IP          string `json:"ip"`
	Name        string `json:"name"`
	PinRequired bool   `json:"pin_required"`
	FW          string `json:"fw"`
	ID          string `json:"id"`
}

func discover() []Found {
	out := []Found{}
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return out
	}
	defer conn.Close()

	conn.SetDeadline(time.Now().Add(2500 * time.Millisecond))

	// широковещательный запрос
	bc, err := net.Dial("udp4", fmt.Sprintf("255.255.255.255:%d", discoveryPort))
	if err == nil {
		bc.Write([]byte("NYB_DISCOVER"))
		bc.Close()
	}

	buf := make([]byte, 512)
	seen := map[string]bool{}
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			break
		}
		text := strings.TrimSpace(string(buf[:n]))
		if !strings.HasPrefix(text, "NYB|") {
			continue
		}
		p := strings.Split(text, "|")
		if len(p) < 6 || seen[p[1]] {
			continue
		}
		seen[p[1]] = true
		out = append(out, Found{
			IP:          p[1],
			Name:        p[2],
			PinRequired: p[3] == "1",
			FW:          p[4],
			ID:          p[5],
		})
	}
	return out
}

// ------------------------------------------------------- планировщик заданий --
func (s *Store) schedulerGC() {
	for {
		time.Sleep(20 * time.Second)
		s.runDueSchedules()
	}
}

func (s *Store) runDueSchedules() {
	now := time.Now()
	// номер дня недели 0=вс
	wd := int(now.Weekday())
	h, m := now.Hour(), now.Minute()
	key := now.Format("2006-01-02 15:04")

	s.mu.Lock()
	var toRun []ScheduleEntry
	for i := range s.schedule {
		e := &s.schedule[i]
		if !e.Enabled || e.LastRun == key {
			continue
		}
		if e.Hour != h || e.Minute != m {
			continue
		}
		if e.Date != "" {
			if e.Date != now.Format("2006-01-02") {
				continue
			}
		} else if !containsInt(e.Weekdays, wd) {
			continue
		}
		e.LastRun = key
		toRun = append(toRun, *e)
	}
	if len(toRun) > 0 {
		s.saveLocked()
	}
	s.mu.Unlock()

	for _, e := range toRun {
		s.mu.RLock()
		d := s.devices[e.DeviceID]
		s.mu.RUnlock()
		if d == nil {
			log.Printf("расписание %q: лента %s не найдена", e.Title, e.DeviceID)
			continue
		}
		if err := deviceJob(d, e.Items); err != nil {
			log.Printf("расписание %q: %v", e.Title, err)
			continue
		}
		log.Printf("расписание выполнено: %s", e.Title)
		s.audit("scheduler", "задача «"+e.Title+"» отправлена на "+e.DeviceID)
	}
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------- роуты ----
type API struct {
	st  *Store
	port int
	// stopServer останавливает сервер (задаётся в main)
	stopServer func()
}

func writeJSONR(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func errJSON(w http.ResponseWriter, code int, msg string) {
	writeJSONR(w, code, map[string]string{"error": msg})
}

func (a *API) routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSONR(w, 200, map[string]any{"ok": true, "version": appVersion})
	})

	// -------- вход --------
	mux.HandleFunc("/api/login", a.login)
	mux.HandleFunc("/api/logout", a.logout)
	mux.HandleFunc("/api/me", a.me)
	mux.HandleFunc("/api/password", a.changePassword)

	// -------- ленты --------
	mux.HandleFunc("/api/devices", a.devices)
	mux.HandleFunc("/api/devices/", a.deviceAction)
	mux.HandleFunc("/api/discover", a.discoverHandler)

	// -------- календарь --------
	mux.HandleFunc("/api/schedule", a.schedule)
	mux.HandleFunc("/api/schedule/", a.scheduleItem)

	// -------- код --------
	mux.HandleFunc("/api/snippets", a.snippets)
	mux.HandleFunc("/api/snippets/", a.snippetItem)

	// -------- обновления --------
	mux.HandleFunc("/api/updates", a.updates)
	mux.HandleFunc("/api/updates/", a.updateItem)

	// -------- аккаунты (только супер) --------
	mux.HandleFunc("/api/accounts", a.accounts)
	mux.HandleFunc("/api/accounts/", a.accountItem)

	// -------- опрос от ленты и публичный каталог --------
	mux.HandleFunc("/api/device/", a.devicePoll)
	mux.HandleFunc("/api/public/updates", a.publicUpdates)

	// -------- загрузка прошивки на ленту --------
	mux.HandleFunc("/api/firmware", a.firmwareInfo)
	mux.HandleFunc("/api/firmware/upload", a.firmwareUpload)
	mux.HandleFunc("/api/firmware/list", a.firmwareList)
	mux.HandleFunc("/firmware/", a.firmwareServe)

	// -------- система --------
	mux.HandleFunc("/api/system/cleanup", a.systemCleanup)
	mux.HandleFunc("/api/system/recovery", a.systemRecovery)
	mux.HandleFunc("/api/system/shutdown", a.systemShutdown)

	// -------- статика --------
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatalf("не удалось подключить встроенные файлы: %v", err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))
}

// ---- вход и аккаунты ----
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		errJSON(w, 405, "метод не поддерживается")
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Pin      string `json:"pin"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		errJSON(w, 400, "ожидается JSON")
		return
	}

	a.st.mu.RLock()
	cfgPin := a.st.cfg.PIN
	acc, exists := a.st.cfg.Accounts[in.Username]
	a.st.mu.RUnlock()

	// PIN 2358 по умолчанию — открывает вход, если он не изменён
	pinOK := subtle.ConstantTimeCompare([]byte(in.Pin), []byte(cfgPin)) == 1
	passOK := exists && subtle.ConstantTimeCompare([]byte(hashPass(in.Password)), []byte(acc.PassHash)) == 1

	if !exists || !passOK {
		time.Sleep(400 * time.Millisecond)
		errJSON(w, 401, "Неверный логин или пароль")
		return
	}
	if !pinOK && in.Pin != "" {
		errJSON(w, 401, "Неверный PIN-код")
		return
	}
	if !pinOK && in.Pin == "" && cfgPin != "" {
		errJSON(w, 401, "Введите PIN-код")
		return
	}

	tok := a.st.newSession(acc.Username, acc.Role)
	http.SetCookie(w, &http.Cookie{
		Name: "nyb_sid", Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600,
	})

	a.st.mu.Lock()
	acc2 := a.st.cfg.Accounts[in.Username]
	acc2.LastSeen = nowStr()
	a.st.cfg.Accounts[in.Username] = acc2
	a.st.saveLocked()
	a.st.mu.Unlock()

	a.st.audit(acc.Username, "вход в систему")
	writeJSONR(w, 200, map[string]any{"ok": true, "username": acc.Username, "role": acc.Role})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	a.st.dropSession(cookieToken(r))
	http.SetCookie(w, &http.Cookie{Name: "nyb_sid", Value: "", Path: "/", MaxAge: -1})
	writeJSONR(w, 200, map[string]any{"ok": true})
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" {
		writeJSONR(w, 200, map[string]any{"auth": false})
		return
	}
	writeJSONR(w, 200, map[string]any{
		"auth": true, "username": sess.Username, "role": sess.Role, "super": super,
	})
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}
	var in struct{ Old, New string }
	json.NewDecoder(r.Body).Decode(&in)
	if len(in.New) < 6 {
		errJSON(w, 400, "Пароль короче 6 символов")
		return
	}

	a.st.mu.Lock()
	acc := a.st.cfg.Accounts[sess.Username]
	ok := subtle.ConstantTimeCompare([]byte(hashPass(in.Old)), []byte(acc.PassHash)) == 1
	if ok {
		acc.PassHash = hashPass(in.New)
		a.st.cfg.Accounts[sess.Username] = acc
		a.st.saveLocked()
	}
	a.st.mu.Unlock()

	if !ok {
		errJSON(w, 403, "Старый пароль неверен")
		return
	}
	a.st.audit(sess.Username, "смена пароля")
	writeJSONR(w, 200, map[string]any{"ok": true})
}

func (a *API) accounts(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}
	if !super {
		errJSON(w, 403, "Только суперпользователь")
		return
	}

	switch r.Method {
	case "GET":
		a.st.mu.RLock()
		list := []map[string]any{}
		for _, acc := range a.st.cfg.Accounts {
			list = append(list, map[string]any{
				"username": acc.Username, "role": acc.Role,
				"created": acc.Created, "last_seen": acc.LastSeen,
			})
		}
		pin := a.st.cfg.PIN
		a.st.mu.RUnlock()
		writeJSONR(w, 200, map[string]any{"accounts": list, "pin": pin})

	case "POST":
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			errJSON(w, 400, "ожидается JSON")
			return
		}
		in.Username = strings.TrimSpace(in.Username)
		if in.Username == "" || len(in.Password) < 6 {
			errJSON(w, 400, "Логин обязателен, пароль от 6 символов")
			return
		}
		if in.Role != "super" && in.Role != "operator" {
			in.Role = "operator"
		}

		a.st.mu.Lock()
		if _, ok := a.st.cfg.Accounts[in.Username]; ok {
			a.st.mu.Unlock()
			errJSON(w, 409, "Такой логин уже есть")
			return
		}
		a.st.cfg.Accounts[in.Username] = Account{
			Username: in.Username, PassHash: hashPass(in.Password),
			Role: in.Role, Created: nowStr(),
		}
		a.st.saveLocked()
		a.st.mu.Unlock()

		a.st.audit(sess.Username, "создан аккаунт "+in.Username)
		writeJSONR(w, 200, map[string]any{"ok": true})

	default:
		errJSON(w, 405, "метод не поддерживается")
	}
}

func (a *API) accountItem(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" || !super {
		errJSON(w, 403, "Только суперпользователь")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/accounts/")

	if r.Method == "DELETE" {
		if name == defaultAdminU {
			errJSON(w, 400, "Нельзя удалить главного администратора")
			return
		}
		a.st.mu.Lock()
		delete(a.st.cfg.Accounts, name)
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "удалён аккаунт "+name)
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}

	// смена PIN на /api/accounts/pin
	if name == "pin" && r.Method == "POST" {
		var in struct{ Pin string }
		json.NewDecoder(r.Body).Decode(&in)
		if len(in.Pin) != 4 {
			errJSON(w, 400, "PIN — 4 цифры")
			return
		}
		a.st.mu.Lock()
		a.st.cfg.PIN = in.Pin
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "сменён PIN приложения")
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}

	errJSON(w, 404, "не найдено")
}

// ---- ленты ----
func (a *API) devices(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	switch r.Method {
	case "GET":
		a.st.mu.RLock()
		list := make([]*Device, 0, len(a.st.devices))
		for _, d := range a.st.devices {
			cp := *d
			list = append(list, &cp)
		}
		a.st.mu.RUnlock()

		for _, d := range list {
			st, err := deviceStatus(d)
			if err == nil {
				d.Online = true
				d.Status = st
				if v, ok := st["fw"].(string); ok {
					d.FW = v
				}
			} else {
				d.Online = false
				d.Error = err.Error()
			}
		}

		a.st.mu.Lock()
		for _, d := range list {
			if orig, ok := a.st.devices[d.ID]; ok {
				orig.Online = d.Online
				orig.FW = d.FW
				if d.Online {
					orig.LastSeen = float64(time.Now().Unix())
				}
			}
		}
		a.st.saveLocked()
		a.st.mu.Unlock()

		writeJSONR(w, 200, map[string]any{"devices": list})

	case "POST":
		var in struct{ IP, Name, ID, Pin string }
		json.NewDecoder(r.Body).Decode(&in)
		in.IP = strings.TrimSpace(in.IP)
		if in.IP == "" {
			errJSON(w, 400, "Укажите IP-адрес")
			return
		}
		tmp := &Device{IP: in.IP, Pin: in.Pin}
		st, err := deviceStatus(tmp)
		if err != nil {
			errJSON(w, 400, err.Error())
			return
		}
		id := in.ID
		if id == "" {
			if v, ok := st["id"].(string); ok && v != "" {
				id = v
			} else {
				id = strings.ReplaceAll(in.IP, ".", "-")
			}
		}
		name := in.Name
		if name == "" {
			if v, ok := st["name"].(string); ok {
				name = v
			}
		}
		d := &Device{
			ID: id, Name: name, IP: in.IP, Pin: in.Pin,
			PinRequired: st["pin_req"] == true,
			LastSeen:    float64(time.Now().Unix()),
		}
		if v, ok := st["fw"].(string); ok {
			d.FW = v
		}
		a.st.mu.Lock()
		a.st.devices[id] = d
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "добавлена лента "+id+" ("+in.IP+")")
		writeJSONR(w, 200, map[string]any{"ok": true, "device": d})

	default:
		errJSON(w, 405, "метод не поддерживается")
	}
}

func (a *API) deviceAction(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/api/devices/")
	parts := strings.Split(rest, "/")
	id := parts[0]

	if r.Method == "DELETE" {
		a.st.mu.Lock()
		delete(a.st.devices, id)
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "удалена лента "+id)
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}
	if r.Method == "GET" {
		a.st.mu.RLock()
		d := a.st.devices[id]
		a.st.mu.RUnlock()
		if d == nil {
			errJSON(w, 404, "лента не найдена")
			return
		}
		st, err := deviceStatus(d)
		if err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		writeJSONR(w, 200, st)
		return
	}

	if len(parts) < 2 {
		errJSON(w, 400, "неверный адрес")
		return
	}
	action := parts[1]

	a.st.mu.RLock()
	d := a.st.devices[id]
	a.st.mu.RUnlock()
	if d == nil {
		errJSON(w, 404, "лента не найдена")
		return
	}

	var in map[string]any
	json.NewDecoder(r.Body).Decode(&in)

	switch action {
	case "job":
		raw, _ := json.Marshal(in["items"])
		var items []JobItem
		if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
			errJSON(w, 400, "Список items пуст или некорректен")
			return
		}
		for i := range items {
			items[i].Text = strings.TrimSpace(items[i].Text)
			if items[i].Text == "" {
				errJSON(w, 400, fmt.Sprintf("Пункт %d: пустой текст", i+1))
				return
			}
			if len([]rune(items[i].Text)) > 200 {
				errJSON(w, 400, fmt.Sprintf("Пункт %d: текст длиннее 200 символов", i+1))
				return
			}
			if items[i].Effect < 0 || items[i].Effect > 3 {
				errJSON(w, 400, fmt.Sprintf("Пункт %d: эффект 0..3", i+1))
				return
			}
			if items[i].Speed < 5 || items[i].Speed > 300 {
				errJSON(w, 400, fmt.Sprintf("Пункт %d: скорость 5..300", i+1))
				return
			}
			if items[i].PauseMs < 0 || items[i].PauseMs > 10000 {
				errJSON(w, 400, fmt.Sprintf("Пункт %d: пауза 0..10000", i+1))
				return
			}
		}
		if err := deviceJob(d, items); err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		a.st.mu.Lock()
		if dev, ok := a.st.devices[id]; ok {
			dev.LastJob = map[string]any{"items": items}
			dev.LastJobAt = nowStr()
		}
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "текст отправлен на "+id)
		writeJSONR(w, 200, map[string]any{"ok": true})

	case "command":
		cmd, _ := in["cmd"].(string)
		if strings.TrimSpace(cmd) == "" {
			errJSON(w, 400, "Пустая команда")
			return
		}
		res, err := deviceCommand(d, cmd)
		if err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		a.st.audit(sess.Username, "команда на "+id+": "+cmd)
		writeJSONR(w, 200, map[string]any{"ok": true, "result": res})

	case "demo":
		on, _ := in["on"].(bool)
		cmd := "DEMO:0"
		if on {
			cmd = "DEMO:1"
		}
		if sc, ok := in["scene"]; ok && sc != nil {
			n := int(sc.(float64))
			cmd = fmt.Sprintf("DEMON:%d", n)
		}
		if _, err := deviceCommand(d, cmd); err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		a.st.audit(sess.Username, "демо "+cmd+" на "+id)
		writeJSONR(w, 200, map[string]any{"ok": true})

	case "brightness":
		v, _ := in["value"].(float64)
		if v < 0 {
			v = 0
		}
		if v > 160 {
			v = 160
		}
		if _, err := deviceCommand(d, fmt.Sprintf("BRIGHT:%d", int(v))); err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		writeJSONR(w, 200, map[string]any{"ok": true})

	case "pin":
		newPin, _ := in["pin"].(string)
		if len(newPin) != 4 {
			errJSON(w, 400, "PIN — 4 цифры")
			return
		}
		if _, err := deviceCommand(d, "PIN:"+newPin); err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		a.st.mu.Lock()
		if dev, ok := a.st.devices[id]; ok {
			if newPin == "0000" {
				dev.Pin = ""
			} else {
				dev.Pin = newPin
			}
			dev.PinRequired = newPin != "0000"
		}
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "PIN ленты "+id+" изменён")
		writeJSONR(w, 200, map[string]any{"ok": true})

	case "ota":
		url, _ := in["url"].(string)
		if !strings.HasPrefix(url, "http") {
			errJSON(w, 400, "Ссылка должна начинаться с http")
			return
		}
		res, err := deviceCommand(d, "OTA:"+url)
		if err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		a.st.audit(sess.Username, "OTA на "+id+": "+url)
		writeJSONR(w, 200, map[string]any{"ok": true, "result": res})

	default:
		errJSON(w, 404, "неизвестное действие")
	}
}

func (a *API) discoverHandler(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	found := discover()
	a.st.mu.Lock()
	for _, f := range found {
		if d, ok := a.st.devices[f.ID]; ok {
			d.IP = f.IP
			d.FW = f.FW
			d.PinRequired = f.PinRequired
			d.LastSeen = float64(time.Now().Unix())
		} else {
			a.st.devices[f.ID] = &Device{
				ID: f.ID, Name: f.Name, IP: f.IP,
				PinRequired: f.PinRequired, FW: f.FW,
				LastSeen: float64(time.Now().Unix()),
			}
		}
	}
	a.st.saveLocked()
	a.st.mu.Unlock()

	if len(found) > 0 {
		a.st.audit(sess.Username, fmt.Sprintf("поиск лент: найдено %d", len(found)))
	}
	writeJSONR(w, 200, map[string]any{"found": found, "count": len(found)})
}

// ---- календарь ----
func (a *API) schedule(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	switch r.Method {
	case "GET":
		a.st.mu.RLock()
		list := append([]ScheduleEntry{}, a.st.schedule...)
		a.st.mu.RUnlock()
		writeJSONR(w, 200, map[string]any{"schedule": list})

	case "POST":
		var e ScheduleEntry
		if json.NewDecoder(r.Body).Decode(&e) != nil {
			errJSON(w, 400, "ожидается JSON")
			return
		}
		if strings.TrimSpace(e.Title) == "" || len(e.Items) == 0 {
			errJSON(w, 400, "Нужны название и хотя бы один пункт")
			return
		}
		if e.Hour < 0 || e.Hour > 23 || e.Minute < 0 || e.Minute > 59 {
			errJSON(w, 400, "Время: часы 0..23, минуты 0..59")
			return
		}
		if e.Date == "" && len(e.Weekdays) == 0 {
			errJSON(w, 400, "Выберите дни недели или дату")
			return
		}
		e.ID = randomHex(6)
		e.Created = nowStr()
		e.CreatedBy = sess.Username
		a.st.mu.Lock()
		a.st.schedule = append(a.st.schedule, e)
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "создана задача «"+e.Title+"»")
		writeJSONR(w, 200, map[string]any{"ok": true, "entry": e})

	default:
		errJSON(w, 405, "метод не поддерживается")
	}
}

func (a *API) scheduleItem(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/schedule/")
	parts := strings.Split(rest, "/")
	id := parts[0]

	if r.Method == "DELETE" {
		a.st.mu.Lock()
		out := a.st.schedule[:0]
		for _, e := range a.st.schedule {
			if e.ID != id {
				out = append(out, e)
			}
		}
		a.st.schedule = out
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "удалена задача "+id)
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}

	// POST /api/schedule/<id>/run — выполнить сейчас
	if r.Method == "POST" && len(parts) > 1 && parts[1] == "run" {
		a.st.mu.RLock()
		var entry *ScheduleEntry
		for i := range a.st.schedule {
			if a.st.schedule[i].ID == id {
				entry = &a.st.schedule[i]
				break
			}
		}
		var d *Device
		if entry != nil {
			d = a.st.devices[entry.DeviceID]
		}
		a.st.mu.RUnlock()

		if entry == nil {
			errJSON(w, 404, "задача не найдена")
			return
		}
		if d == nil {
			errJSON(w, 404, "лента не найдена")
			return
		}
		if err := deviceJob(d, entry.Items); err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		a.st.audit(sess.Username, "задача «"+entry.Title+"» запущена вручную")
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}

	errJSON(w, 404, "не найдено")
}

// ---- код ----
func (a *API) snippets(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	switch r.Method {
	case "GET":
		a.st.mu.RLock()
		list := append([]Snippet{}, a.st.snippets...)
		a.st.mu.RUnlock()
		writeJSONR(w, 200, map[string]any{"snippets": list})

	case "POST":
		var sn Snippet
		if json.NewDecoder(r.Body).Decode(&sn) != nil {
			errJSON(w, 400, "ожидается JSON")
			return
		}
		if strings.TrimSpace(sn.Code) == "" {
			errJSON(w, 400, "Код пуст")
			return
		}
		if sn.Title == "" {
			sn.Title = "Без названия"
		}
		sn.ID = randomHex(6)
		sn.Created = nowStr()
		sn.Author = sess.Username
		a.st.mu.Lock()
		a.st.snippets = append(a.st.snippets, sn)
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "сохранён код «"+sn.Title+"»")
		writeJSONR(w, 200, map[string]any{"ok": true, "snippet": sn})

	default:
		errJSON(w, 405, "метод не поддерживается")
	}
}

func (a *API) snippetItem(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/snippets/")

	if r.Method == "DELETE" {
		a.st.mu.Lock()
		out := a.st.snippets[:0]
		for _, s := range a.st.snippets {
			if s.ID != id {
				out = append(out, s)
			}
		}
		a.st.snippets = out
		a.st.saveLocked()
		a.st.mu.Unlock()
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}

	// POST /api/snippets/<id>/run — отправить код на ленту
	if r.Method == "POST" {
		parts := strings.Split(id, "/")
		if len(parts) == 2 && parts[1] == "run" {
			a.st.mu.RLock()
			var sn *Snippet
			for i := range a.st.snippets {
				if a.st.snippets[i].ID == parts[0] {
					sn = &a.st.snippets[i]
					break
				}
			}
			a.st.mu.RUnlock()
			if sn == nil {
				errJSON(w, 404, "код не найден")
				return
			}
			var in struct {
				DeviceID string `json:"device_id"`
			}
			json.NewDecoder(r.Body).Decode(&in)

			a.st.mu.RLock()
			d := a.st.devices[in.DeviceID]
			a.st.mu.RUnlock()
			if d == nil {
				errJSON(w, 404, "лента не найдена")
				return
			}
			res, err := deviceCommand(d, strings.TrimSpace(sn.Code))
			if err != nil {
				errJSON(w, 502, err.Error())
				return
			}
			a.st.audit(sess.Username, "код «"+sn.Title+"» отправлен на "+in.DeviceID)
			writeJSONR(w, 200, map[string]any{"ok": true, "result": res})
			return
		}
	}

	errJSON(w, 404, "не найдено")
}

// ---- обновления ----
func (a *API) updates(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	switch r.Method {
	case "GET":
		a.st.mu.RLock()
		list := append([]Update{}, a.st.updates...)
		a.st.mu.RUnlock()
		writeJSONR(w, 200, map[string]any{"updates": list, "current": appVersion})

	case "POST":
		if !super {
			errJSON(w, 403, "Только суперпользователь")
			return
		}
		var u Update
		if json.NewDecoder(r.Body).Decode(&u) != nil {
			errJSON(w, 400, "ожидается JSON")
			return
		}
		if strings.TrimSpace(u.Version) == "" {
			errJSON(w, 400, "Укажите версию")
			return
		}
		u.ID = randomHex(6)
		u.Date = nowStr()
		u.Author = sess.Username
		a.st.mu.Lock()
		a.st.updates = append([]Update{u}, a.st.updates...)
		a.st.saveLocked()
		a.st.mu.Unlock()
		a.st.audit(sess.Username, "обновление "+u.Version+" добавлено")
		writeJSONR(w, 200, map[string]any{"ok": true, "update": u})

	default:
		errJSON(w, 405, "метод не поддерживается")
	}
}

func (a *API) updateItem(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" || !super {
		errJSON(w, 403, "Только суперпользователь")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/updates/")

	if r.Method == "DELETE" {
		a.st.mu.Lock()
		out := a.st.updates[:0]
		for _, u := range a.st.updates {
			if u.ID != id {
				out = append(out, u)
			}
		}
		a.st.updates = out
		a.st.saveLocked()
		a.st.mu.Unlock()
		writeJSONR(w, 200, map[string]any{"ok": true})
		return
	}

	errJSON(w, 404, "не найдено")
}

// ---- опрос от ленты ----
// Лента сама опрашивает сервер. Сервер работает по схеме «отправка на ленту»,
// поэтому на запрос задания отвечает 204, а по статусу обновляет IP ленты.
func (a *API) devicePoll(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/device/"), "/")
	if len(parts) < 2 {
		errJSON(w, 400, "неверный адрес")
		return
	}
	id, action := parts[0], parts[1]

	switch {
	case action == "job" && r.Method == "GET":
		w.WriteHeader(http.StatusNoContent)
	case action == "status" && r.Method == "POST":
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		a.st.mu.Lock()
		if d, ok := a.st.devices[id]; ok && err == nil {
			if !strings.Contains(d.IP, ":") {
				d.IP = host
			}
			d.LastSeen = float64(time.Now().Unix())
			a.st.saveLocked()
		}
		a.st.mu.Unlock()
		writeJSONR(w, 200, map[string]any{"ok": true})
	default:
		errJSON(w, 404, "не найдено")
	}
}

func (a *API) publicUpdates(w http.ResponseWriter, r *http.Request) {
	a.st.mu.RLock()
	out := make([]map[string]string, 0, len(a.st.updates))
	for _, u := range a.st.updates {
		out = append(out, map[string]string{
			"version": u.Version, "title": u.Title, "notes": u.Notes, "date": u.Date,
		})
	}
	a.st.mu.RUnlock()
	writeJSONR(w, 200, map[string]any{"current": appVersion, "updates": out})
}

// ---- прошивка ----

// ---- загрузка прошивки файлом ----
func (a *API) firmwareUpload(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" || !super {
		errJSON(w, 403, "Только суперпользователь")
		return
	}
	if r.Method != "POST" {
		errJSON(w, 405, "метод не поддерживается")
		return
	}

	// 64 МБ хватает с запасом: прошивка ESP32 ~1.9 МБ
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		errJSON(w, 400, "Ожидается файл (.bin) до 64 МБ")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		errJSON(w, 400, "Файл не получен")
		return
	}
	defer file.Close()

	name := filepath.Base(hdr.Filename)
	if !strings.HasSuffix(strings.ToLower(name), ".bin") {
		errJSON(w, 400, "Нужен файл прошивки с расширением .bin")
		return
	}
	// имя только из безопасных символов
	safe := make([]rune, 0, len(name))
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_' {
			safe = append(safe, c)
		} else if c == ' ' {
			safe = append(safe, '_')
		}
	}
	name = string(safe)
	if name == "" || name == ".bin" {
		errJSON(w, 400, "Некорректное имя файла")
		return
	}

	dir := filepath.Join(a.st.dataDir, "firmware")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		errJSON(w, 500, "Не удалось создать папку прошивок")
		return
	}
	full := filepath.Join(dir, name)

	dst, err := os.Create(full)
	if err != nil {
		errJSON(w, 500, "Не удалось сохранить файл")
		return
	}
	written, err := io.Copy(dst, file)
	dst.Close()
	if err != nil {
		os.Remove(full)
		errJSON(w, 500, "Ошибка записи файла")
		return
	}
	if written < 1024 {
		os.Remove(full)
		errJSON(w, 400, "Файл слишком мал для прошивки")
		return
	}

	url := fmt.Sprintf("http://%s:%d/firmware/%s", localIP(), a.port, name)
	saveHTML := r.FormValue("note")
	_ = saveHTML

	a.st.audit(sess.Username, "загружена прошивка "+name)
	writeJSONR(w, 200, map[string]any{
		"ok": true, "file": name, "size": written, "url": url,
	})
}

func (a *API) firmwareList(w http.ResponseWriter, r *http.Request) {
	if sess, _ := a.st.auth(r); sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}
	dir := filepath.Join(a.st.dataDir, "firmware")
	entries, _ := os.ReadDir(dir)

	list := []map[string]any{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".bin") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		list = append(list, map[string]any{
			"file": e.Name(),
			"size": info.Size(),
			"date": info.ModTime().Format("02.01.2006 15:04"),
			"url":  fmt.Sprintf("http://%s:%d/firmware/%s", localIP(), a.port, e.Name()),
		})
	}
	writeJSONR(w, 200, map[string]any{"files": list})
}

// ---- очистка мусора ----
func (a *API) systemCleanup(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" || !super {
		errJSON(w, 403, "Только суперпользователь")
		return
	}

	removed := []string{}
	freed := int64(0)

	a.st.mu.RLock()
	usedFiles := map[string]bool{}
	for _, u := range a.st.updates {
		if u.URL != "" {
			usedFiles[filepath.Base(u.URL)] = true
		}
	}
	a.st.mu.RUnlock()

	dir := filepath.Join(a.st.dataDir, "firmware")
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || usedFiles[e.Name()] {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(e.Name()), ".bin") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if info, err := e.Info(); err == nil {
				freed += info.Size()
			}
			if os.Remove(full) == nil {
				removed = append(removed, e.Name())
			}
		}
	}

	// временные файлы
	if entries, err := os.ReadDir(a.st.dataDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".tmp") {
				continue
			}
			full := filepath.Join(a.st.dataDir, e.Name())
			if info, err := e.Info(); err == nil {
				freed += info.Size()
			}
			if os.Remove(full) == nil {
				removed = append(removed, e.Name())
			}
		}
	}

	// журнал действий старше 30 дней
	logPath := a.st.path("audit.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() > 1<<20 {
		_ = os.Truncate(logPath, 0)
		freed += info.Size()
		removed = append(removed, "audit.log (очищен)")
	}

	a.st.audit(sess.Username, fmt.Sprintf("очистка: удалено %d объектов", len(removed)))
	writeJSONR(w, 200, map[string]any{
		"ok": true, "removed": removed, "freed": freed,
	})
}

// ---- режим восстановления ----
func (a *API) systemRecovery(w http.ResponseWriter, r *http.Request) {
	sess, _ := a.st.auth(r)
	if sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}

	var in struct {
		Confirm string `json:"confirm"`
		Full    bool   `json:"full"`
	}
	json.NewDecoder(r.Body).Decode(&in)

	if strings.TrimSpace(in.Confirm) != "ВОССТАНОВИТЬ" {
		errJSON(w, 400, "Для подтверждения введите слово ВОССТАНОВИТЬ")
		return
	}

	a.st.mu.Lock()
	// аккаунты сбрасываются всегда: это и есть восстановление доступа
	a.st.cfg.Accounts = map[string]Account{
		defaultAdminU: {
			Username: defaultAdminU,
			PassHash: hashPass(defaultAdminP),
			Role:     "super",
			Created:  nowStr(),
		},
	}
	a.st.cfg.PIN = defaultPIN
	if in.Full {
		a.st.devices = map[string]*Device{}
		a.st.schedule = nil
		a.st.snippets = nil
	}
	a.st.saveLocked()
	a.st.mu.Unlock()

	a.st.sessMu.Lock()
	a.st.sessions = map[string]Session{}
	a.st.sessMu.Unlock()

	a.st.audit("recovery", fmt.Sprintf("режим восстановления, полный сброс: %v", in.Full))

	writeJSONR(w, 200, map[string]any{
		"ok": true,
		"login":    defaultAdminU,
		"password": defaultAdminP,
		"pin":      defaultPIN,
		"full":     in.Full,
	})
}

// ---- остановка сервера ----
func (a *API) systemShutdown(w http.ResponseWriter, r *http.Request) {
	sess, super := a.st.auth(r)
	if sess.Username == "" || !super {
		errJSON(w, 403, "Только суперпользователь")
		return
	}
	if r.Method != "POST" {
		errJSON(w, 405, "метод не поддерживается")
		return
	}

	var in struct{ Confirm bool `json:"confirm"` }
	json.NewDecoder(r.Body).Decode(&in)
	if !in.Confirm {
		errJSON(w, 400, "Нужно подтверждение")
		return
	}

	a.st.audit(sess.Username, "остановка сервера из меню")
	writeJSONR(w, 200, map[string]any{"ok": true, "message": "Сервер останавливается"})

	// даём ответу уйти, затем гасим
	if a.stopServer != nil {
		go func() {
			time.Sleep(400 * time.Millisecond)
			a.stopServer()
		}()
	}
}

func (a *API) firmwareInfo(w http.ResponseWriter, r *http.Request) {
	if sess, _ := a.st.auth(r); sess.Username == "" {
		errJSON(w, 403, "Нужен вход")
		return
	}
	a.st.mu.RLock()
	list := append([]Update{}, a.st.updates...)
	a.st.mu.RUnlock()
	writeJSONR(w, 200, map[string]any{
		"server_url": "http://" + localIP() + ":8080",
		"updates":    list,
		"note":       "Ссылка на файл прошивки передаётся ленте командой OTA",
	})
}

func (a *API) firmwareServe(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/firmware/")
	name = filepath.Base(name)
	full := filepath.Join(a.st.dataDir, "firmware", name)
	if !strings.HasPrefix(filepath.Clean(full), filepath.Clean(a.st.dataDir)) {
		http.Error(w, "forbidden", 403)
		return
	}
	http.ServeFile(w, r, full)
}

// --------------------------------------------------------------------- main ---
func main() {
	port := 8080
	if len(os.Args) > 1 {
		if p, err := strconv.Atoi(os.Args[1]); err == nil {
			port = p
		}
	}

	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	dataDir := filepath.Join(exeDir, "data")

	st := newStore(dataDir)
	go st.schedulerGC()

	srv := &http.Server{
		Addr:    fmt.Sprintf("0.0.0.0:%d", port),
	}

	api := &API{st: st, port: port}
	// остановка из меню: гасим сервер штатно
	api.stopServer = func() {
		log.Println("Остановка сервера по команде из меню")
		srv.Close()
	}

	mux := http.NewServeMux()
	api.routes(mux)
	srv.Handler = logging(mux)

	ip := localIP()
	log.Printf("NYBanner Server %s", appVersion)
	log.Printf("Панель управления: http://%s:%d/", ip, port)
	log.Printf("Адрес для лент:    http://%s:%d", ip, port)
	log.Printf("Данные: %s", dataDir)

	if !hasConsole() {
		go openBrowser(fmt.Sprintf("http://127.0.0.1:%d/", port))
	}

	// корректная остановка по Ctrl+C
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		log.Println("Остановка…")
		srv.Close()
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		msg := fmt.Sprintf("Не удалось запустить сервер на порту %d.\n\n%s\n\n"+
			"Возможные причины:\n"+
			"• порт занят другой программой\n"+
			"• брандмауэр блокирует приложение\n\n"+
			"Попробуйте другой порт: NYBanner_Server.exe 8090", port, err)
		log.Println(msg)
		showErrorBox("NYBanner — ошибка запуска", msg)
		os.Exit(1)
	}
}

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}

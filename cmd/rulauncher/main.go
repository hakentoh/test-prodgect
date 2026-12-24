// Команда rulauncher — простой русский лаунчер локального сервера.
// Кладётся в корень сервера (рядом с config.yaml и bin/).
package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var page string

// Порядок важен: gateway подключается к gameserver.
var services = []struct{ name, ready string }{
	{"gameserver", "127.0.0.1:9502"},
	{"gateway", "127.0.0.1:9501"},
	{"admin", "127.0.0.1:9503"},
}

const adminURL = "http://127.0.0.1:8080/"

type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

type app struct {
	mu    sync.Mutex // сериализует запуск, остановку и копирование
	root  string
	token string
	host  string
	procs []proc
}

type settings struct {
	GamePath string `json:"game_path"`
	Region   string `json:"region"`
}

func (a *app) settings() settings {
	s := settings{Region: "CN"}
	if data, err := os.ReadFile(filepath.Join(a.root, "rulauncher.json")); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func (a *app) saveGame(path string) error {
	path = strings.Trim(strings.TrimSpace(path), `"`)
	if !strings.EqualFold(filepath.Base(path), "rf4_x64.exe") {
		return errors.New("укажите полный путь к файлу rf4_x64.exe")
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return errors.New("файл игры не найден")
	}
	s := a.settings()
	s.GamePath = path
	data, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(filepath.Join(a.root, "rulauncher.json"), data, 0o600)
}

func alive(p proc) bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (a *app) running() int {
	n := 0
	for _, p := range a.procs {
		if alive(p) {
			n++
		}
	}
	return n
}

func portBusy(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func (a *app) command(name string) (*exec.Cmd, *os.File, error) {
	exe := filepath.Join(a.root, "bin", name+".exe")
	if _, err := os.Stat(exe); err != nil {
		return nil, nil, fmt.Errorf("нет файла bin\\%s.exe: соберите сервер скриптом build.ps1", name)
	}
	if err := os.MkdirAll(filepath.Join(a.root, "logs"), 0o755); err != nil {
		return nil, nil, err
	}
	log, err := os.OpenFile(filepath.Join(a.root, "logs", name+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(exe, "-config", "config.yaml")
	cmd.Dir, cmd.Stdout, cmd.Stderr = a.root, log, log
	detach(cmd)
	return cmd, log, nil
}

func (a *app) ensureConfig() error {
	target := filepath.Join(a.root, "config.yaml")
	if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := os.ReadFile(filepath.Join(a.root, "config.example.yaml"))
	if err != nil {
		return errors.New("нет config.yaml и config.example.yaml: положите лаунчер в папку сервера")
	}
	return os.WriteFile(target, data, 0o600)
}

func (a *app) start() error {
	if a.running() > 0 {
		return errors.New("сервер уже запущен")
	}
	for _, s := range services {
		if portBusy(s.ready) {
			return fmt.Errorf("порт %s занят: возможно, сервер уже запущен в другом окне", s.ready)
		}
	}
	if err := a.ensureConfig(); err != nil {
		return err
	}
	seed, log, err := a.command("seed")
	if err != nil {
		return err
	}
	err = seed.Run()
	log.Close()
	if err != nil {
		return errors.New("не удалось подготовить базу, см. logs\\seed.log")
	}
	a.procs = nil
	for _, s := range services {
		cmd, log, err := a.command(s.name)
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			a.stop()
			return err
		}
		p := proc{cmd, make(chan struct{})}
		go func() { _ = cmd.Wait(); log.Close(); close(p.done) }()
		a.procs = append(a.procs, p)
		if !waitReady(p, s.ready) {
			a.stop()
			return fmt.Errorf("%s не запустился, см. logs\\%s.log", s.name, s.name)
		}
	}
	return nil
}

func waitReady(p proc, addr string) bool {
	client := http.Client{Timeout: time.Second}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if !alive(p) {
			return false
		}
		if res, err := client.Get("http://" + addr + "/readyz"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return true
			}
		}
	}
	return false
}

// stop гасит службы в обратном порядке, сначала мягко.
func (a *app) stop() {
	for i := len(a.procs) - 1; i >= 0; i-- {
		p := a.procs[i]
		if !alive(p) {
			continue
		}
		if interrupt(p.cmd.Process) == nil {
			select {
			case <-p.done:
				continue
			case <-time.After(10 * time.Second):
			}
		}
		_ = p.cmd.Process.Kill()
		<-p.done
	}
	a.procs = nil
}

// backup копирует сохранения, настройки и сертификаты. Только при остановленном сервере.
func (a *app) backup() (string, error) {
	if a.running() > 0 || portBusy(services[0].ready) {
		return "", errors.New("сначала остановите сервер")
	}
	if _, err := os.Stat(filepath.Join(a.root, "data")); err != nil {
		return "", errors.New("сохранений пока нет")
	}
	name := filepath.Join("backups", time.Now().Format("2006-01-02_15-04-05.000"))
	for _, item := range []string{"data", "certs", "config.yaml"} {
		err := filepath.WalkDir(filepath.Join(a.root, item), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !d.Type().IsRegular() {
				return err
			}
			rel, err := filepath.Rel(a.root, path)
			if err != nil {
				return err
			}
			return copyFile(path, filepath.Join(a.root, name, rel))
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return name, nil
}

func copyFile(from, to string) (err error) {
	if err = os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	_, err = io.Copy(out, in)
	return err
}

func (a *app) play() error {
	s := a.settings()
	if s.GamePath == "" {
		return errors.New("сначала укажите путь к игре")
	}
	cmd := exec.Command(s.GamePath, "-region", s.Region)
	cmd.Dir = filepath.Dir(s.GamePath)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *app) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Защита от чужих сайтов в браузере: свой Host и секретный токен.
		if r.Host != a.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, page)
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("X-Token") != a.token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		var err error
		message := ""
		switch r.URL.Path {
		case "/status":
		case "/start":
			if err = a.start(); err == nil {
				message = "Сервер запущен"
			}
		case "/stop":
			a.stop()
			message = "Сервер остановлен"
		case "/backup":
			var name string
			if name, err = a.backup(); err == nil {
				message = "Копия сохранена: " + name
			}
		case "/game":
			if err = a.saveGame(r.FormValue("path")); err == nil {
				message = "Путь к игре сохранён"
			}
		case "/play":
			if err = a.play(); err == nil {
				message = "Игра запускается"
			}
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			message = "Ошибка: " + err.Error()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": message, "running": a.running(), "total": len(services),
			"game": a.settings().GamePath, "admin": adminURL,
		})
	})
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		fmt.Println(err)
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println(err)
		return
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		fmt.Println(err)
		return
	}
	a := &app{root: filepath.Dir(exe), token: hex.EncodeToString(secret), host: listener.Addr().String()}
	url := "http://" + a.host + "/#" + a.token
	fmt.Println("Лаунчер:", url)
	fmt.Println("Не закрывайте это окно. Выход: Ctrl+C.")
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, shutdownSignals...)
	go func() { _ = http.Serve(listener, a.handler()) }()
	openBrowser(url)
	<-signals
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stop()
}

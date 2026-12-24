package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBackup(t *testing.T) {
	a := &app{root: t.TempDir()}
	if portBusy(services[0].ready) {
		t.Skip("порт сервера занят")
	}
	if _, err := a.backup(); err == nil {
		t.Fatal("копия без сохранений должна быть ошибкой")
	}
	if err := os.Mkdir(filepath.Join(a.root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.root, "data", "save.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := a.backup()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(a.root, name, "data", "save.db")); err != nil || string(got) != "x" {
		t.Fatalf("копия: %q %v", got, err)
	}
}

func TestForeignRequestsRejected(t *testing.T) {
	a := &app{root: t.TempDir(), token: "secret", host: "127.0.0.1:1"}
	for _, c := range []struct {
		host, token string
		want        int
	}{{"127.0.0.1:1", "secret", 200}, {"127.0.0.1:1", "", 403}, {"evil.example", "secret", 403}} {
		r := httptest.NewRequest(http.MethodPost, "/status", nil)
		r.Host = c.host
		r.Header.Set("X-Token", c.token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%+v: %d", c, w.Code)
		}
	}
}

func TestGamePathMustBeGame(t *testing.T) {
	a := &app{root: t.TempDir()}
	if a.saveGame(filepath.Join(a.root, "other.exe")) == nil {
		t.Fatal("принят посторонний файл")
	}
}

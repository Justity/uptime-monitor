package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apispec "github.com/Justity/uptime-monitor/api"
	"github.com/Justity/uptime-monitor/internal/config"
)

func TestApp_LifecycleAndHotReload(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.ToSlash(filepath.Join(dir, "app.db"))
	cfgPath := filepath.Join(dir, "config.yaml")

	writeCfg := func(title, monitorID, monitorName string) {
		yamlCfg := `server:
  listen: "127.0.0.1:0"
storage:
  driver: sqlite
  dsn: file:` + dbPath + `
auth:
  enabled: true
  api_keys:
    - name: viewer-user
      role: viewer
      key: viewer-tok
    - name: admin-user
      role: admin
      key: admin-tok
status_page:
  enabled: true
  title: "` + title + `"
monitors:
  - id: ` + monitorID + `
    name: "` + monitorName + `"
    type: http
    target: http://127.0.0.1:1/unreachable
    interval: 10s
    timeout: 1s
    public: true
`
		if err := os.WriteFile(cfgPath, []byte(yamlCfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeCfg("Initial Status", "mon-one", "Monitor One")

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application, err := New(ctx, cfgPath, cfg, logger, Options{
		OpenAPISpec: apispec.OpenAPIYAML,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- application.Run(ctx)
	}()

	baseURL := "http://" + application.ListenAddr()

	resp, err := http.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz error = %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz status = %d", resp.StatusCode)
	}

	writeCfg("Reloaded Status", "mon-two", "Monitor Two")

	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/admin/reload", nil)
	req.Header.Set("Authorization", "Bearer viewer-tok")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer reload status = %d, want 403", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, baseURL+"/api/v1/admin/reload", nil)
	req.Header.Set("Authorization", "Bearer admin-tok")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin reload status = %d, want 200", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, baseURL+"/api/v1/monitors", nil)
	req.Header.Set("Authorization", "Bearer viewer-tok")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var monResp struct {
		Monitors []struct {
			ID string `json:"id"`
		} `json:"monitors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&monResp); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(monResp.Monitors) != 1 || monResp.Monitors[0].ID != "mon-two" {
		t.Fatalf("expected mon-two after reload, got %+v", monResp.Monitors)
	}

	resp, err = http.Get(baseURL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Reloaded Status") {
		t.Fatalf("expected updated status title after reload")
	}

	resp, err = http.Get(baseURL + "/api/v1/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	specBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(specBody), "openapi: 3.1.0") {
		t.Fatalf("unexpected openapi response: status=%d", resp.StatusCode)
	}

	resp, err = http.Get(baseURL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	metricsBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(metricsBody), "uptime_monitor_build_info") {
		t.Fatalf("unexpected metrics response: status=%d", resp.StatusCode)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

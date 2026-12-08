package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestGUIServerEndpoints(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	app := NewApp(cfgPath)
	h := app.Handler()

	// 1. Index HTML
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "GTA VI Spotify Radio") {
		t.Fatalf("GET / missing title")
	}

	// 2. POST & GET config persistence
	newCfg := Config{
		Lang:      "ja",
		PS5IP:     "192.168.1.99",
		VSPPort:   9125,
		Mode:      "windows",
		AppFilter: "spotify",
		AutoPush:  true,
		AutoPause: false,
	}
	body, _ := json.Marshal(newCfg)
	req = httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/config status=%d", rec.Code)
	}

	// Reload in a fresh App instance to verify config.json persistence
	app2 := NewApp(cfgPath)
	req = httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec = httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec, req)
	var got Config
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if got.Lang != "ja" || got.PS5IP != "192.168.1.99" || got.AutoPause != false {
		t.Fatalf("unexpected persisted config: %+v", got)
	}

	// 3. Cover PNG
	req = httptest.NewRequest(http.MethodGet, "/api/cover.png", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/cover.png status=%d", rec.Code)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("cover.png is not valid PNG")
	}

	// 4. State endpoint
	app.setTrack("Test Song", "Test Artist", "Spotify.exe", "Playing", nil)
	req = httptest.NewRequest(http.MethodGet, "/api/state", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/state status=%d", rec.Code)
	}
	var st stateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if st.TrackTitle != "Test Song" || st.TrackArtist != "Test Artist" || st.CoverVersion < 1 {
		t.Fatalf("unexpected state: %+v", st)
	}
}

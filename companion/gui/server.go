package gui

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gta6-spotify-companion/assets"
	"gta6-spotify-companion/audio"
	"gta6-spotify-companion/cover"
	"gta6-spotify-companion/elfldr"
	"gta6-spotify-companion/spotify"
	"gta6-spotify-companion/vsp"
	"gta6-spotify-companion/winmedia"
)

//go:embed index.html
var indexHTML []byte

const (
	DefaultListenAddr = "127.0.0.1:18666"
	AppVersion        = "1.2.3"
)

type Config struct {
	Lang          string `json:"lang"`
	PS5IP         string `json:"ps5_ip"`
	VSPPort       int    `json:"vsp_port"`
	Mode          string `json:"mode"`
	AppFilter     string `json:"app_filter"`
	AudioDeviceID string `json:"audio_device_id"`
	GainPct       int    `json:"gain_pct"`
	AutoPush      bool   `json:"auto_push"`
	AutoPause     bool   `json:"auto_pause"`
	RomajiJP      bool   `json:"romaji_jp"`
}

func defaultConfig() Config {
	return Config{
		Lang:          "",
		PS5IP:         "",
		VSPPort:       vsp.DefaultPort,
		Mode:          "windows",
		AppFilter:     "",
		AudioDeviceID: "",
		GainPct:       160,
		AutoPush:      true,
		AutoPause:     true,
		RomajiJP:      true,
	}
}

type logBuffer struct {
	mu    sync.Mutex
	lines []string
	max   int
	seq   int
	part  string
}

func newLogBuffer(maxLines int) *logBuffer {
	return &logBuffer{max: maxLines}
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	s := l.part + strings.ReplaceAll(string(p), "\r\n", "\n")
	parts := strings.Split(s, "\n")
	l.part = parts[len(parts)-1]
	for _, line := range parts[:len(parts)-1] {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		l.lines = append(l.lines, line)
		l.seq++
	}
	if len(l.lines) > l.max {
		l.lines = append([]string(nil), l.lines[len(l.lines)-l.max:]...)
	}
	return len(p), nil
}

func (l *logBuffer) Snapshot() ([]string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cp := make([]string, len(l.lines))
	copy(cp, l.lines)
	return cp, l.seq
}

func (l *logBuffer) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = nil
	l.seq++
}

type safeLogWriter struct {
	buf *logBuffer
}

func (w safeLogWriter) Write(p []byte) (int, error) {
	_, _ = w.buf.Write(p)
	_, _ = os.Stderr.Write(p)
	return len(p), nil
}

type App struct {
	cfgPath string
	logs    *logBuffer

	mu         sync.Mutex
	cfg        Config
	running    bool
	cancelSess context.CancelFunc
	client     *vsp.Client
	mediaFn    func(cmd string)
	gainFn     func(pct int)

	trackTitle  string
	trackArtist string
	trackApp    string
	trackStatus string

	coverPNG []byte
	coverVer int

	quitOnce sync.Once
	quitCh   chan struct{}
}

func NewApp(cfgPath string) *App {
	a := &App{
		cfgPath: cfgPath,
		logs:    newLogBuffer(160),
		cfg:     defaultConfig(),
		quitCh:  make(chan struct{}),
	}
	a.setCoverRGBA(cover.DefaultSpotifyIcon())
	a.loadConfig()
	return a
}

func defaultConfigPath() string {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		return filepath.Join(dir, "config.json")
	}
	return "config.json"
}

func (a *App) loadConfig() {
	if a.cfgPath == "" {
		return
	}
	data, err := os.ReadFile(a.cfgPath)
	if err != nil {
		return
	}
	c := defaultConfig()
	if err := json.Unmarshal(data, &c); err != nil {
		return
	}
	if c.VSPPort <= 0 {
		c.VSPPort = vsp.DefaultPort
	}
	if c.Mode == "" {
		c.Mode = "windows"
	}
	if c.GainPct < 10 || c.GainPct > 400 {
		c.GainPct = 160
	}
	a.mu.Lock()
	a.cfg = c
	a.mu.Unlock()
}

func (a *App) saveConfig(c Config) {
	if c.VSPPort <= 0 {
		c.VSPPort = vsp.DefaultPort
	}
	if c.Mode == "" {
		c.Mode = "windows"
	}
	if c.GainPct < 10 || c.GainPct > 400 {
		c.GainPct = 160
	}
	a.mu.Lock()
	a.cfg = c
	a.mu.Unlock()

	if a.cfgPath == "" {
		return
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(a.cfgPath, data, 0644); err != nil {
		// Fallback to user config dir if exe directory is read-only
		if dir, derr := os.UserConfigDir(); derr == nil {
			altDir := filepath.Join(dir, "GTA6SpotifyRadio")
			_ = os.MkdirAll(altDir, 0755)
			_ = os.WriteFile(filepath.Join(altDir, "config.json"), data, 0644)
		}
	}
}

func (a *App) setCoverRGBA(rgba []byte) {
	if len(rgba) != cover.TotalBytes {
		return
	}
	img := &image.NRGBA{
		Pix:    rgba,
		Stride: cover.Size * 4,
		Rect:   image.Rect(0, 0, cover.Size, cover.Size),
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return
	}
	a.mu.Lock()
	a.coverPNG = buf.Bytes()
	a.coverVer++
	a.mu.Unlock()
}

func (a *App) setTrack(title, artist, appName, status string, coverRGBA []byte) {
	a.mu.Lock()
	a.trackTitle = title
	a.trackArtist = artist
	a.trackApp = appName
	a.trackStatus = status
	a.mu.Unlock()
	if len(coverRGBA) == cover.TotalBytes {
		a.setCoverRGBA(coverRGBA)
	}
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", a.handleIndex)
	mux.HandleFunc("/api/config", a.handleConfig)
	mux.HandleFunc("/api/state", a.handleState)
	mux.HandleFunc("/api/cover.png", a.handleCover)
	mux.HandleFunc("/api/icon.png", a.handleIcon)
	mux.HandleFunc("/api/audio-devices", a.handleAudioDevices)
	mux.HandleFunc("/api/open-mixer", a.handleOpenMixer)
	mux.HandleFunc("/api/gain", a.handleGain)
	mux.HandleFunc("/api/start", a.handleStart)
	mux.HandleFunc("/api/stop", a.handleStop)
	mux.HandleFunc("/api/push", a.handlePush)
	mux.HandleFunc("/api/shutdown-ps5", a.handleShutdownPS5)
	mux.HandleFunc("/api/media", a.handleMedia)
	mux.HandleFunc("/api/clear-logs", a.handleClearLogs)
	mux.HandleFunc("/api/quit", a.handleQuit)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(indexHTML)
}

func (a *App) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		c := a.cfg
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, c)
	case http.MethodPost:
		var c Config
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		a.saveConfig(c)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

type stateResponse struct {
	AppVersion    string   `json:"app_version"`
	Running       bool     `json:"running"`
	PS5Connected  bool     `json:"ps5_connected"`
	GTAFound      bool     `json:"gta_found"`
	RIReady       bool     `json:"ri_ready"`
	InVehicle     bool     `json:"in_vehicle"`
	Listening     bool     `json:"listening"`
	Volume        int      `json:"volume"`
	GainPct       int      `json:"gain_pct"`
	QueuedFrames  uint32   `json:"queued_frames"`
	StagingFrames uint32   `json:"staging_frames"`
	Underruns     uint32   `json:"underruns"`
	TrackTitle    string   `json:"track_title"`
	TrackArtist   string   `json:"track_artist"`
	TrackApp      string   `json:"track_app"`
	TrackStatus   string   `json:"track_status"`
	CoverVersion  int      `json:"cover_version"`
	Logs          []string `json:"logs"`
	LogSeq        int      `json:"log_seq"`
}

func (a *App) handleState(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	resp := stateResponse{
		AppVersion:   AppVersion,
		Running:      a.running,
		Volume:       100,
		GainPct:      a.cfg.GainPct,
		TrackTitle:   a.trackTitle,
		TrackArtist:  a.trackArtist,
		TrackApp:     a.trackApp,
		TrackStatus:  a.trackStatus,
		CoverVersion: a.coverVer,
	}
	client := a.client
	a.mu.Unlock()

	if client != nil && client.IsConnected() {
		resp.PS5Connected = true
		if st, ok := client.Status(); ok {
			resp.GTAFound = (st.Flags & vsp.FlagGTAFound) != 0
			resp.RIReady = (st.Flags & vsp.FlagRIReady) != 0
			resp.InVehicle = (st.Flags & vsp.FlagInVehicle) != 0
			resp.Listening = (st.Flags & vsp.FlagListening) != 0
			resp.Volume = int(st.Volume)
			resp.QueuedFrames = st.QueuedFrames
			resp.StagingFrames = st.StagingFrames
			resp.Underruns = st.Underruns
		}
	}

	resp.Logs, resp.LogSeq = a.logs.Snapshot()
	writeJSON(w, http.StatusOK, resp)
}

func (a *App) handleCover(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	data := a.coverPNG
	a.mu.Unlock()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (a *App) handleIcon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(assets.SpotifyIconPNG)
}

func (a *App) handleAudioDevices(w http.ResponseWriter, r *http.Request) {
	devs, err := winmedia.ListRenderDevices()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"devices": []winmedia.AudioDevice{}, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devs})
}

func (a *App) handleOpenMixer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	OpenVolumeMixer()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleGain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		GainPct int `json:"gain_pct"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.GainPct < 10 {
		req.GainPct = 10
	}
	if req.GainPct > 300 {
		req.GainPct = 300
	}
	a.mu.Lock()
	c := a.cfg
	c.GainPct = req.GainPct
	fn := a.gainFn
	a.mu.Unlock()
	a.saveConfig(c)
	if fn != nil {
		fn(req.GainPct)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gain_pct": req.GainPct})
}

func (a *App) handlePush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var c Config
	if err := json.NewDecoder(r.Body).Decode(&c); err == nil && c.PS5IP != "" {
		a.saveConfig(c)
	} else {
		a.mu.Lock()
		c = a.cfg
		a.mu.Unlock()
	}
	if strings.TrimSpace(c.PS5IP) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "PS5 IP is required"})
		return
	}
	log.Printf("[elfldr] pushing embedded vi-spotify.elf (%d bytes) to %s:9021 ...", len(assets.ViSpotifyELF), c.PS5IP)
	if err := elfldr.PushELFBytes(c.PS5IP, 9021, assets.ViSpotifyELF); err != nil {
		log.Printf("[elfldr] push failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[elfldr] vi-spotify.elf pushed successfully!")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleShutdownPS5(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var c Config
	if err := json.NewDecoder(r.Body).Decode(&c); err == nil && c.PS5IP != "" {
		a.saveConfig(c)
	} else {
		a.mu.Lock()
		c = a.cfg
		a.mu.Unlock()
	}
	if strings.TrimSpace(c.PS5IP) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "PS5 IP is required"})
		return
	}

	a.stopSession()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	targetPort := probeVSPPort(ctx, c.PS5IP, c.VSPPort)

	done := make(chan error, 1)
	var cl *vsp.Client
	cl = vsp.NewClient(vsp.ClientConfig{
		Host:       c.PS5IP,
		Port:       targetPort,
		InitVolume: 0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] sending SHUTDOWN to %s:%d (gta_pid=%d)", c.PS5IP, targetPort, w.GTAPid)
			err := cl.SendShutdown()
			time.Sleep(120 * time.Millisecond)
			cancel()
			done <- err
		},
	})
	go cl.Run(ctx)

	select {
	case err := <-done:
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case <-ctx.Done():
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("PS5 %s:%d not responding", c.PS5IP, targetPort)})
	}
}

func (a *App) handleStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var c Config
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	c.PS5IP = strings.TrimSpace(c.PS5IP)
	if c.PS5IP == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "PS5 IP is required"})
		return
	}
	if c.VSPPort <= 0 {
		c.VSPPort = vsp.DefaultPort
	}
	a.saveConfig(c)
	a.startSession(c)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.stopSession()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Cmd string `json:"cmd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	fn := a.mediaFn
	a.mu.Unlock()
	if fn == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Stream is not running"})
		return
	}
	fn(req.Cmd)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.logs.Clear()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	go func() {
		time.Sleep(120 * time.Millisecond)
		a.stopSession()
		a.quitOnce.Do(func() { close(a.quitCh) })
	}()
}

func (a *App) stopSession() {
	a.mu.Lock()
	cancel := a.cancelSess
	a.cancelSess = nil
	a.running = false
	a.client = nil
	a.mediaFn = nil
	a.gainFn = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
		log.Printf("[gui] radio session stopped")
	}
}

// probeVSPPort tests whether the PS5 payload answers VSP_HELLO on preferred port;
// if preferred is 9125 and unresponsive, it retries across 9125..9128 for up to ~4s
// (giving vi-spotify.elf time to finish its 1.5s UDP 9118 lock wait).
func probeVSPPort(ctx context.Context, host string, preferred int) int {
	if preferred <= 0 {
		preferred = vsp.DefaultPort
	}
	candidates := []int{preferred}
	if preferred == vsp.DefaultPort {
		candidates = append(candidates, preferred+1, preferred+2, preferred+3)
	}
	for attempt := 0; attempt < 6; attempt++ {
		if ctx.Err() != nil {
			return preferred
		}
		for _, port := range candidates {
			if testVSPHandshake(host, port) {
				if port != preferred {
					log.Printf("[gui] port %d unresponsive, auto-switched to fallback port %d", preferred, port)
				}
				return port
			}
		}
		select {
		case <-ctx.Done():
			return preferred
		case <-time.After(500 * time.Millisecond):
		}
	}
	return preferred
}

func quickProbeVSPPort(host string, preferred int) (int, uint32, bool) {
	if preferred <= 0 {
		preferred = vsp.DefaultPort
	}
	candidates := []int{preferred}
	if preferred == vsp.DefaultPort {
		candidates = append(candidates, preferred+1, preferred+2, preferred+3)
	}
	for _, port := range candidates {
		if appVer, ok := testVSPHandshakeTimeout(host, port, 350*time.Millisecond); ok {
			return port, appVer, true
		}
	}
	return 0, 0, false
}

func testVSPHandshake(host string, port int) bool {
	_, ok := testVSPHandshakeTimeout(host, port, 400*time.Millisecond)
	return ok
}

func testVSPHandshakeTimeout(host string, port int, timeout time.Duration) (uint32, bool) {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), timeout)
	if err != nil {
		return 0, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout + 200*time.Millisecond))

	hello := vsp.Hello{
		ProtoVer:      vsp.ProtoVer,
		InitVol:       0xFF,
		AutoPauseAway: 1,
	}
	if err := vsp.WriteFrame(conn, vsp.TypeHello, 1, vsp.EncodeHello(hello)); err != nil {
		return 0, false
	}
	hdr, body, err := vsp.ReadFrame(conn)
	if err != nil || hdr.Type != vsp.TypeWelcome {
		return 0, false
	}
	if w, err := vsp.DecodeWelcome(body); err == nil {
		return w.AppVer, true
	}
	return 0, true
}

func (a *App) startSession(c Config) {
	a.stopSession()
	ctx, cancel := context.WithCancel(context.Background())

	a.mu.Lock()
	a.running = true
	a.cancelSess = cancel
	a.trackTitle = ""
	a.trackArtist = ""
	a.trackApp = ""
	a.trackStatus = ""
	a.mu.Unlock()
	a.setCoverRGBA(cover.DefaultSpotifyIcon())

	go func() {
		defer func() {
			a.mu.Lock()
			if a.cancelSess != nil {
				// Only clear state if this goroutine still owns the active session
				a.running = false
				a.client = nil
				a.mediaFn = nil
			}
			a.mu.Unlock()
		}()

		targetPort := 0
		needPush := false
		if port, appVer, ok := quickProbeVSPPort(c.PS5IP, c.VSPPort); ok {
			if c.AutoPush && appVer < vsp.ExpectedPS5AppVer {
				log.Printf("[gui] older PS5 vi-spotify.elf (0x%08x < 0x%08x) detected on :%d, auto-updating ...", appVer, vsp.ExpectedPS5AppVer, port)
				needPush = true
			} else {
				targetPort = port
				if port != c.VSPPort {
					log.Printf("[gui] detected running vi-spotify.elf on fallback port :%d (skipping ELF push)", targetPort)
				} else {
					log.Printf("[gui] vi-spotify.elf v%s already running on :%d (skipping ELF push)", AppVersion, targetPort)
				}
			}
		} else if c.AutoPush {
			needPush = true
		}

		if needPush {
			log.Printf("[elfldr] pushing built-in vi-spotify.elf (%d bytes) to %s:9021 ...", len(assets.ViSpotifyELF), c.PS5IP)
			if err := elfldr.PushELFBytes(c.PS5IP, 9021, assets.ViSpotifyELF); err != nil {
				log.Printf("[elfldr] auto-push warning: %v (will still try connecting to PS5)", err)
			} else {
				log.Printf("[elfldr] pushed OK, waiting for vi-spotify.elf to come online ...")
				select {
				case <-ctx.Done():
					return
				case <-time.After(1500 * time.Millisecond):
				}
			}
		}

		if ctx.Err() != nil {
			return
		}

		if targetPort == 0 {
			targetPort = probeVSPPort(ctx, c.PS5IP, c.VSPPort)
		}

		switch c.Mode {
		case "test":
			a.runTestSession(ctx, c.PS5IP, targetPort, c.AutoPause)
		case "spotify":
			a.runSpotifySession(ctx, c.PS5IP, targetPort, c.AutoPause)
		default:
			a.runWindowsSession(ctx, c.PS5IP, targetPort, c.AutoPause, c.AppFilter, c.AudioDeviceID, c.RomajiJP, c.GainPct)
		}
	}()
}

func (a *App) runWindowsSession(ctx context.Context, host string, port int, autoPause bool, appFilter, deviceID string, romajiJP bool, gainPct int) {
	var bridge *winmedia.Bridge
	client := vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    100,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to %s:%d (gta_pid=%d vol=%d%%)", host, port, w.GTAPid, w.Volume)
		},
		OnCmd: func(cmd vsp.Cmd) {
			if bridge != nil {
				bridge.HandlePS5Cmd(cmd)
			}
		},
	})

	bridge = winmedia.NewBridge(winmedia.BridgeConfig{
		AppFilter: appFilter,
		DeviceID:  deviceID,
		AutoPause: autoPause,
		RomajiJP:  romajiJP,
		GainPct:   gainPct,
		OnTrackChange: func(station, title, artist, appName, status string, coverRGBA []byte) {
			a.setTrack(title, artist, appName, status, coverRGBA)
		},
	}, client)

	a.mu.Lock()
	a.client = client
	a.mediaFn = func(cmd string) {
		log.Printf("[gui->windows] media cmd=%s", cmd)
		bridge.SendMediaCmd(cmd)
	}
	a.gainFn = func(pct int) {
		bridge.SetGainPct(pct)
	}
	a.mu.Unlock()

	go client.Run(ctx)
	if err := bridge.Run(ctx); err != nil && ctx.Err() == nil {
		log.Printf("[windows] bridge error: %v", err)
	}
}

func (a *App) runTestSession(ctx context.Context, host string, port int, autoPause bool) {
	var synth audio.SynthGenerator
	var trackIdx atomic.Int32
	var paused atomic.Bool
	var client *vsp.Client

	sendTrackMeta := func() {
		synth.SetTrack(int(trackIdx.Load()))
		title, artist := synth.TrackInfo()
		status := "Playing"
		if paused.Load() {
			status = "Paused"
		}
		a.setTrack(title, artist, "Synth Test", status, nil)
		if client != nil && client.IsConnected() {
			_ = client.SendFlush()
			_ = client.SendMeta("Spotify Test", title, artist)
		}
	}

	handleMedia := func(cmd string) {
		switch cmd {
		case "next":
			trackIdx.Add(1)
			sendTrackMeta()
		case "prev":
			trackIdx.Add(-1)
			sendTrackMeta()
		case "pause":
			paused.Store(true)
			sendTrackMeta()
		case "resume":
			paused.Store(false)
			sendTrackMeta()
		}
	}

	client = vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to %s:%d (gta_pid=%d vol=%d%%)", host, port, w.GTAPid, w.Volume)
			_ = client.SendCover(cover.DefaultSpotifyIcon())
			sendTrackMeta()
		},
		OnCmd: func(cmd vsp.Cmd) {
			log.Printf("[ps5->test] cmd=%s arg=%d", vsp.CmdName(cmd.CmdID), cmd.Arg)
			switch cmd.CmdID {
			case vsp.CmdNext, vsp.CmdFolder:
				handleMedia("next")
			case vsp.CmdPrev:
				handleMedia("prev")
			case vsp.CmdPause, vsp.CmdAwayPause:
				handleMedia("pause")
			case vsp.CmdResume, vsp.CmdAwayResume:
				handleMedia("resume")
			}
		},
	})

	a.mu.Lock()
	a.client = client
	a.mediaFn = handleMedia
	a.mu.Unlock()

	go client.Run(ctx)
	sendTrackMeta()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !client.IsConnected() || paused.Load() {
				continue
			}
			st, ok := client.Status()
			if ok && st.QueuedFrames+st.StagingFrames > 16000 {
				continue
			}
			_ = client.SendPCM(synth.NextChunk(512))
		}
	}
}

func (a *App) runSpotifySession(ctx context.Context, host string, port int, autoPause bool) {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	var bin string
	for _, p := range []string{
		filepath.Join(exeDir, "go-librespot.exe"),
		filepath.Join(".", "go-librespot.exe"),
		filepath.Join(".", "dist", "go-librespot.exe"),
	} {
		if _, err := os.Stat(p); err == nil {
			bin = p
			break
		}
	}
	if bin == "" {
		log.Printf("[spotify] go-librespot.exe not found next to executable; please use Official Spotify / Windows Audio mode instead")
		return
	}

	var bridge *spotify.Bridge
	client := vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to %s:%d (gta_pid=%d vol=%d%%)", host, port, w.GTAPid, w.Volume)
		},
		OnCmd: func(cmd vsp.Cmd) {
			if bridge != nil {
				bridge.HandlePS5Cmd(cmd)
			}
		},
	})

	bridge = spotify.NewBridge(spotify.BridgeConfig{
		LibrespotBin: bin,
		ConfigDir:    filepath.Join(exeDir, "spotify-data"),
		DeviceName:   "GTA VI Radio",
		AuthType:     "zeroconf",
		AutoPause:    autoPause,
	}, client)

	a.mu.Lock()
	a.client = client
	a.mediaFn = func(cmd string) {
		switch cmd {
		case "next":
			bridge.HandlePS5Cmd(vsp.Cmd{CmdID: vsp.CmdNext})
		case "prev":
			bridge.HandlePS5Cmd(vsp.Cmd{CmdID: vsp.CmdPrev})
		case "pause":
			bridge.HandlePS5Cmd(vsp.Cmd{CmdID: vsp.CmdPause})
		case "resume":
			bridge.HandlePS5Cmd(vsp.Cmd{CmdID: vsp.CmdResume})
		}
	}
	a.mu.Unlock()

	go client.Run(ctx)
	if err := bridge.Run(ctx); err != nil && ctx.Err() == nil {
		log.Printf("[spotify] bridge error: %v", err)
	}
}

// Run starts the local GUI server, opens the standalone app window, and blocks until Quit or signal.
func Run(ctx context.Context, openBrowser bool) error {
	ln, err := net.Listen("tcp", DefaultListenAddr)
	if err != nil {
		// Check if another instance of GTA6-Spotify-Radio is already listening on DefaultListenAddr.
		hc := &http.Client{Timeout: 800 * time.Millisecond}
		if resp, herr := hc.Get("http://" + DefaultListenAddr + "/api/state"); herr == nil {
			var st struct {
				AppVersion string `json:"app_version"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&st)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if st.AppVersion == AppVersion {
					if openBrowser {
						OpenAppWindow("http://" + DefaultListenAddr)
					}
					return nil
				}
				// Older version running on port 18666 -> gracefully stop it and take over!
				if qresp, qerr := hc.Post("http://"+DefaultListenAddr+"/api/quit", "application/json", nil); qerr == nil {
					_ = qresp.Body.Close()
				}
				for i := 0; i < 15; i++ {
					time.Sleep(150 * time.Millisecond)
					if ln2, lerr := net.Listen("tcp", DefaultListenAddr); lerr == nil {
						ln = ln2
						err = nil
						break
					}
				}
			}
		}
		if err != nil {
			// Fallback to any free localhost port
			ln, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return fmt.Errorf("listen gui server: %w", err)
			}
		}
	}

	app := NewApp(defaultConfigPath())
	log.SetOutput(safeLogWriter{buf: app.logs})
	log.SetFlags(log.Ltime)

	url := "http://" + ln.Addr().String()
	log.Printf("[gui] GTA VI Spotify Radio v%s ready at %s (embedded vi-spotify.elf: %d bytes)", AppVersion, url, len(assets.ViSpotifyELF))

	srv := &http.Server{Handler: app.Handler()}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	if openBrowser {
		OpenAppWindow(url)
	}

	select {
	case <-ctx.Done():
	case <-app.quitCh:
	case err := <-errCh:
		return err
	}

	app.stopSession()
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	return nil
}

package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gta6-spotify-companion/audio"
	"gta6-spotify-companion/cover"
	"gta6-spotify-companion/vsp"
)

type BridgeConfig struct {
	LibrespotBin string // path to go-librespot.exe (with Windows TCP pipe support)
	ConfigDir    string // directory for go-librespot config.yml & credentials.json
	DeviceName   string // Spotify Connect device name shown in Spotify app
	AuthType     string // zeroconf | interactive | device_auth
	APIPort      int    // default 3678
	PCMPort      int    // default 19120
	AutoPause    bool   // auto-pause Spotify when GTA VI stops listening to Custom
}

type apiTrack struct {
	URI           string   `json:"uri"`
	Name          string   `json:"name"`
	ArtistNames   []string `json:"artist_names"`
	AlbumName     string   `json:"album_name"`
	AlbumCoverURL *string  `json:"album_cover_url"`
	SampleRate    *int     `json:"sample_rate"`
}

type apiStatus struct {
	Username    string    `json:"username"`
	DeviceName  string    `json:"device_name"`
	ContextName *string   `json:"context_name"`
	Stopped     bool      `json:"stopped"`
	Paused      bool      `json:"paused"`
	Buffering   bool      `json:"buffering"`
	Volume      uint32    `json:"volume"`
	VolumeSteps uint32    `json:"volume_steps"`
	Track       *apiTrack `json:"track"`
}

type Bridge struct {
	cfg    BridgeConfig
	client *vsp.Client
	http   *http.Client

	mu               sync.Mutex
	lastTrackURI     string
	lastCoverURL     string
	lastVol          uint32
	hasVol           bool
	sampleRate       atomic.Int32
	pausedByAway     atomic.Bool
	currentlyPlaying atomic.Bool
}

func NewBridge(cfg BridgeConfig, client *vsp.Client) *Bridge {
	if cfg.DeviceName == "" {
		cfg.DeviceName = "GTA VI Radio"
	}
	if cfg.AuthType == "" {
		cfg.AuthType = "zeroconf"
	}
	if cfg.APIPort <= 0 {
		cfg.APIPort = 3678
	}
	if cfg.PCMPort <= 0 {
		cfg.PCMPort = 19120
	}
	if cfg.ConfigDir == "" {
		cfg.ConfigDir = filepath.Join(".", "spotify-data")
	}
	b := &Bridge{
		cfg:    cfg,
		client: client,
		http:   &http.Client{Timeout: 3 * time.Second},
	}
	b.sampleRate.Store(44100)
	return b
}

func (b *Bridge) apiBase() string {
	return fmt.Sprintf("http://127.0.0.1:%d", b.cfg.APIPort)
}

func (b *Bridge) writeConfig() error {
	if err := os.MkdirAll(b.cfg.ConfigDir, 0755); err != nil {
		return err
	}
	var credYAML string
	switch b.cfg.AuthType {
	case "interactive":
		credYAML = `credentials:
  type: interactive
  interactive:
    callback_port: 8899
`
	case "device_auth":
		credYAML = `credentials:
  type: device_auth
`
	default:
		credYAML = `credentials:
  type: zeroconf
  zeroconf:
    persist_credentials: true
`
	}

	cfgText := fmt.Sprintf(`log_level: info
device_name: %q
device_type: automobile
audio_backend: pipe
audio_output_pipe: "tcp://127.0.0.1:%d"
audio_output_pipe_format: s16le
audio_output_pipe_wait_for_reader: true
bitrate: 320
volume_steps: 100
initial_volume: 100
external_volume: true
zeroconf_enabled: true
server:
  enabled: true
  address: "127.0.0.1"
  port: %d
  image_size: default
%s`, b.cfg.DeviceName, b.cfg.PCMPort, b.cfg.APIPort, credYAML)

	return os.WriteFile(filepath.Join(b.cfg.ConfigDir, "config.yml"), []byte(cfgText), 0644)
}

func (b *Bridge) HandlePS5Cmd(cmd vsp.Cmd) {
	log.Printf("[ps5->spotify] cmd=%s arg=%d", vsp.CmdName(cmd.CmdID), cmd.Arg)
	switch cmd.CmdID {
	case vsp.CmdNext:
		_ = b.postAPI("/player/next", map[string]any{})
	case vsp.CmdPrev:
		_ = b.postAPI("/player/prev", map[string]any{})
	case vsp.CmdPause:
		b.pausedByAway.Store(false)
		_ = b.postAPI("/player/pause", nil)
	case vsp.CmdResume:
		b.pausedByAway.Store(false)
		_ = b.postAPI("/player/resume", nil)
	case vsp.CmdVol:
		vol := cmd.Arg
		if vol < 0 {
			vol = 0
		}
		if vol > 100 {
			vol = 100
		}
		b.mu.Lock()
		b.lastVol = uint32(vol)
		b.hasVol = true
		b.mu.Unlock()
		_ = b.postAPI("/player/volume", map[string]any{"volume": vol, "relative": false})
	case vsp.CmdAwayPause:
		if b.cfg.AutoPause && b.currentlyPlaying.Load() {
			log.Printf("[spotify] GTA VI Custom radio idle -> auto-pausing Spotify")
			b.pausedByAway.Store(true)
			_ = b.postAPI("/player/pause", nil)
		}
	case vsp.CmdAwayResume:
		if b.cfg.AutoPause && b.pausedByAway.Swap(false) {
			log.Printf("[spotify] GTA VI Custom radio active -> auto-resuming Spotify")
			_ = b.postAPI("/player/resume", nil)
		}
	case vsp.CmdFolder:
		// Map wheel L3 (folder switch) to next track or future playlist cycle
		_ = b.postAPI("/player/next", map[string]any{})
	}
}

func (b *Bridge) postAPI(path string, body any) error {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(http.MethodPost, b.apiBase()+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.http.Do(req)
	if err != nil {
		log.Printf("[spotify] POST %s failed: %v", path, err)
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s status %d", path, resp.StatusCode)
	}
	return nil
}

func (b *Bridge) Run(ctx context.Context) error {
	// 1. Start local TCP listener for PCM from go-librespot BEFORE spawning go-librespot
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", b.cfg.PCMPort))
	if err != nil {
		return fmt.Errorf("listen pcm 127.0.0.1:%d: %w", b.cfg.PCMPort, err)
	}
	defer ln.Close()
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	go b.acceptPCMLoop(ctx, ln)

	// 2. Spawn go-librespot subprocess if binary provided
	if b.cfg.LibrespotBin != "" {
		if err := b.writeConfig(); err != nil {
			return fmt.Errorf("write go-librespot config: %w", err)
		}
		go b.runLibrespotLoop(ctx)
	} else {
		log.Printf("[spotify] external go-librespot mode: listening PCM on 127.0.0.1:%d, polling API %s",
			b.cfg.PCMPort, b.apiBase())
	}

	// 3. Send default Spotify wheel icon until first track cover arrives
	_ = b.client.SendCover(cover.DefaultSpotifyIcon())

	// 4. Poll go-librespot HTTP /status for track metadata, cover art, playstate & volume
	b.pollStatusLoop(ctx)
	return nil
}

func (b *Bridge) runLibrespotLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		cmd := exec.CommandContext(ctx, b.cfg.LibrespotBin, "--config_dir", b.cfg.ConfigDir)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		log.Printf("[spotify] starting go-librespot (%s) as %q ...", b.cfg.LibrespotBin, b.cfg.DeviceName)
		if err := cmd.Run(); err != nil && ctx.Err() == nil {
			log.Printf("[spotify] go-librespot exited (%v), restarting in 3s...", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (b *Bridge) acceptPCMLoop(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		log.Printf("[spotify] PCM stream connected from go-librespot")
		b.streamPCM(ctx, conn)
		_ = conn.Close()
		log.Printf("[spotify] PCM stream closed")
	}
}

func (b *Bridge) streamPCM(ctx context.Context, conn net.Conn) {
	inRate := int(b.sampleRate.Load())
	rs := audio.NewStereoResampler(inRate, audio.TargetSampleRate)
	rawBuf := make([]byte, 4096) // 1024 stereo S16LE frames
	var leftover []byte

	// Smooth real-time + PS5 watermark pacing (keeps total buffer around ~0.30s = 14400 frames)
	const maxBufferedFrames = 17000
	var lastStatusRPos uint32
	var inFlightFrames uint32

	for {
		if ctx.Err() != nil {
			return
		}
		curRate := int(b.sampleRate.Load())
		if curRate > 0 && curRate != inRate {
			inRate = curRate
			rs.Reset(inRate)
			log.Printf("[spotify] resampler switched input rate -> %d Hz", inRate)
		}

		n, err := conn.Read(rawBuf)
		if n > 0 {
			data := rawBuf[:n]
			if len(leftover) > 0 {
				data = append(leftover, data...)
				leftover = nil
			}
			rem := len(data) % 4
			if rem != 0 {
				leftover = append([]byte(nil), data[len(data)-rem:]...)
				data = data[:len(data)-rem]
			}
			if len(data) > 0 {
				pcm48 := rs.Process(data)
				outFrames := uint32(len(pcm48) / 4)
				if outFrames > 0 && b.client.IsConnected() {
					for ctx.Err() == nil && b.client.IsConnected() {
						st, ok := b.client.Status()
						if !ok || (st.Flags&vsp.FlagRIReady) == 0 {
							time.Sleep(time.Duration(outFrames) * time.Second / audio.TargetSampleRate)
							inFlightFrames = 0
							break
						}
						if st.RPos != lastStatusRPos {
							lastStatusRPos = st.RPos
							inFlightFrames = 0
						}
						if st.QueuedFrames+st.StagingFrames+inFlightFrames < maxBufferedFrames {
							break
						}
						time.Sleep(8 * time.Millisecond)
					}
					if err := b.client.SendPCM(pcm48); err != nil {
						log.Printf("[spotify] send PCM failed: %v", err)
					} else {
						inFlightFrames += outFrames
					}
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (b *Bridge) pollStatusLoop(ctx context.Context) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.pollOnce()
		}
	}
}

func (b *Bridge) pollOnce() {
	resp, err := b.http.Get(b.apiBase() + "/status")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}

	var st apiStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return
	}

	playing := !st.Stopped && !st.Paused && st.Track != nil
	b.currentlyPlaying.Store(playing)
	if playing {
		b.pausedByAway.Store(false)
	}

	// Sync sample rate
	if st.Track != nil && st.Track.SampleRate != nil && *st.Track.SampleRate > 0 {
		b.sampleRate.Store(int32(*st.Track.SampleRate))
	}

	// Sync volume from Spotify App -> PS5 RI_STATE.gain
	if st.VolumeSteps > 0 {
		pct := st.Volume * 100 / st.VolumeSteps
		if pct > 100 {
			pct = 100
		}
		b.mu.Lock()
		changedVol := !b.hasVol || b.lastVol != pct
		if changedVol {
			b.lastVol = pct
			b.hasVol = true
		}
		b.mu.Unlock()
		if changedVol && b.client.IsConnected() {
			_ = b.client.SendVolume(uint8(pct))
		}
	}

	if st.Track == nil || st.Track.URI == "" {
		return
	}

	b.mu.Lock()
	trackChanged := st.Track.URI != b.lastTrackURI
	var coverURL string
	if st.Track.AlbumCoverURL != nil {
		coverURL = *st.Track.AlbumCoverURL
	}
	coverChanged := coverURL != "" && coverURL != b.lastCoverURL
	if trackChanged {
		b.lastTrackURI = st.Track.URI
	}
	if coverChanged {
		b.lastCoverURL = coverURL
	}
	b.mu.Unlock()

	if trackChanged {
		station := "Spotify"
		if st.ContextName != nil && strings.TrimSpace(*st.ContextName) != "" {
			station = strings.TrimSpace(*st.ContextName)
		}
		artist := strings.Join(st.Track.ArtistNames, ", ")
		log.Printf("[spotify] now playing: [%s] %s - %s", station, st.Track.Name, artist)
		if b.client.IsConnected() {
			_ = b.client.SendFlush()
			_ = b.client.SendMeta(station, st.Track.Name, artist)
		}
	}

	if coverChanged {
		go func(u string) {
			rgba, err := cover.FetchAndResizeRGBA(u)
			if err != nil {
				log.Printf("[spotify] cover fetch failed (%s): %v", u, err)
				return
			}
			if b.client.IsConnected() {
				if err := b.client.SendCover(rgba); err != nil {
					log.Printf("[spotify] cover send failed: %v", err)
				} else {
					log.Printf("[spotify] album cover synced (128x128 RGBA)")
				}
			}
		}(coverURL)
	}
}

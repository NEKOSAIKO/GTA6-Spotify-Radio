//go:build windows

package winmedia

import (
	"context"
	"encoding/binary"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"gta6-spotify-companion/cover"
	"gta6-spotify-companion/textnorm"
	"gta6-spotify-companion/vsp"
)

type BridgeConfig struct {
	AppFilter     string // e.g. "spotify" (preferred SMTC app substring, empty = auto)
	DeviceID      string // optional WASAPI render endpoint ID (empty = default speaker)
	AutoPause     bool   // auto-pause Windows media when leaving GTA VI Custom radio
	RomajiJP      bool   // transliterate Japanese Kana -> Romaji & JP Kanji -> Simplified Chinese for GTA VI wheel
	GainPct       int    // PCM volume gain percentage (10..300, default 160)
	OnTrackChange func(station, title, artist, app, status string, coverRGBA []byte)
}

type Bridge struct {
	cfg    BridgeConfig
	client *vsp.Client
	smtc   *SMTCBridge

	mu           sync.Mutex
	lastTrackKey string

	playing      atomic.Bool
	pausedByAway atomic.Bool
	gainPct      atomic.Int32
}

func NewBridge(cfg BridgeConfig, client *vsp.Client) *Bridge {
	if cfg.GainPct <= 0 {
		cfg.GainPct = 160
	}
	b := &Bridge{
		cfg:    cfg,
		client: client,
	}
	b.gainPct.Store(int32(cfg.GainPct))
	b.smtc = NewSMTCBridge(cfg.AppFilter, b.handleMediaUpdate)
	return b
}

func (b *Bridge) SetGainPct(pct int) {
	if pct < 0 {
		pct = 0
	}
	if pct > 400 {
		pct = 400
	}
	b.gainPct.Store(int32(pct))
}

func (b *Bridge) handleMediaUpdate(info MediaInfo, thumbBytes []byte) {
	isPlaying := strings.EqualFold(info.Status, "Playing")
	b.playing.Store(isPlaying)
	if isPlaying {
		b.pausedByAway.Store(false)
	}

	if info.Title == "" {
		return
	}

	trackKey := info.Title + "|" + info.Artist
	b.mu.Lock()
	changed := trackKey != b.lastTrackKey
	if changed {
		b.lastTrackKey = trackKey
	}
	b.mu.Unlock()

	station := "Spotify"
	lowerApp := strings.ToLower(info.App)
	if lowerApp != "" && !strings.Contains(lowerApp, "spotify") && !strings.Contains(lowerApp, "edge") && !strings.Contains(lowerApp, "chrome") {
		station = "PC Radio"
	}

	if changed {
		wheelTitle := textnorm.NormalizeForGTAWheel(info.Title, b.cfg.RomajiJP)
		wheelArtist := textnorm.NormalizeForGTAWheel(info.Artist, b.cfg.RomajiJP)
		if wheelTitle != info.Title || wheelArtist != info.Artist {
			log.Printf("[windows] now playing (%s, %s): %s - %s (GTA wheel: %s - %s)", info.App, info.Status, info.Title, info.Artist, wheelTitle, wheelArtist)
		} else {
			log.Printf("[windows] now playing (%s, %s): %s - %s", info.App, info.Status, info.Title, info.Artist)
		}
		if b.client.IsConnected() {
			_ = b.client.SendFlush()
		}
		// Always call SendMeta even before PS5 connects so vsp.Client caches & replays it on connect
		_ = b.client.SendMeta(station, wheelTitle, wheelArtist)
		if b.cfg.OnTrackChange != nil {
			b.cfg.OnTrackChange(station, info.Title, info.Artist, info.App, info.Status, nil)
		}
	} else if b.cfg.OnTrackChange != nil {
		b.cfg.OnTrackChange(station, info.Title, info.Artist, info.App, info.Status, nil)
	}

	if len(thumbBytes) > 0 {
		go func(raw []byte, st, ti, ar, ap, status string) {
			rgba, err := cover.DecodeAndResizeRGBA(raw)
			if err != nil {
				return
			}
			_ = b.client.SendCover(cover.CircleMaskRGBA(rgba))
			if b.cfg.OnTrackChange != nil {
				b.cfg.OnTrackChange(st, ti, ar, ap, status, rgba)
			}
		}(thumbBytes, station, info.Title, info.Artist, info.App, info.Status)
	} else if changed {
		// Fall back to Spotify green emblem when a track has no thumbnail
		_ = b.client.SendCover(cover.DefaultSpotifyIcon())
	}
}

func (b *Bridge) SendMediaCmd(cmd string) {
	if b.smtc != nil {
		b.smtc.SendCommand(cmd)
	}
}

func (b *Bridge) HandlePS5Cmd(cmd vsp.Cmd) {
	log.Printf("[ps5->windows] cmd=%s arg=%d", vsp.CmdName(cmd.CmdID), cmd.Arg)
	switch cmd.CmdID {
	case vsp.CmdNext, vsp.CmdFolder:
		b.smtc.SendCommand("next")
	case vsp.CmdPrev:
		b.smtc.SendCommand("prev")
	case vsp.CmdPause:
		b.pausedByAway.Store(false)
		b.smtc.SendCommand("pause")
	case vsp.CmdResume:
		b.pausedByAway.Store(false)
		b.smtc.SendCommand("resume")
	case vsp.CmdAwayPause:
		if b.cfg.AutoPause && b.playing.Load() {
			log.Printf("[windows] GTA VI Custom radio idle -> auto-pausing Windows media")
			b.pausedByAway.Store(true)
			b.smtc.SendCommand("pause")
		}
	case vsp.CmdAwayResume:
		if b.cfg.AutoPause && b.pausedByAway.Swap(false) {
			log.Printf("[windows] GTA VI Custom radio active -> auto-resuming Windows media")
			b.smtc.SendCommand("resume")
		}
	}
}

func (b *Bridge) Run(ctx context.Context) error {
	// Send default Spotify green icon immediately
	_ = b.client.SendCover(cover.DefaultSpotifyIcon())

	go b.smtc.Run(ctx)

	log.Printf("[windows] starting WASAPI Loopback capture -> PS5 48kHz S16LE Stereo (gain=%d%%)...", b.gainPct.Load())
	return CaptureLoopback(ctx, b.cfg.DeviceID, func(pcm48k []byte) {
		if !b.client.IsConnected() {
			return
		}
		st, ok := b.client.Status()
		if ok && (st.Flags&vsp.FlagRIReady) != 0 && st.QueuedFrames+st.StagingFrames > 22000 {
			// Drop excess real-time loopback frame to keep latency low (<0.45s)
			return
		}
		if g := int(b.gainPct.Load()); g != 100 {
			applyGainSoftLimitS16LE(pcm48k, float64(g)/100.0)
		}
		_ = b.client.SendPCM(pcm48k)
	})
}

// applyGainSoftLimitS16LE scales interleaved 16-bit little-endian PCM in place
// with a smooth tanh soft-limiter above 0.85 so boosting to 160%~300% sounds
// punchy and loud without harsh digital clipping.
func applyGainSoftLimitS16LE(pcm []byte, gain float64) {
	n := len(pcm) &^ 1
	for i := 0; i < n; i += 2 {
		s := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		v := (float64(s) / 32768.0) * gain
		// Soft-clip only beyond +-0.85 so normal dynamics stay transparent
		if v > 0.85 {
			v = 0.85 + 0.15*math.Tanh((v-0.85)/0.15)
		} else if v < -0.85 {
			v = -0.85 + 0.15*math.Tanh((v+0.85)/0.15)
		}
		iv := int(math.Round(v * 32767.0))
		if iv > 32767 {
			iv = 32767
		} else if iv < -32768 {
			iv = -32768
		}
		binary.LittleEndian.PutUint16(pcm[i:i+2], uint16(int16(iv)))
	}
}

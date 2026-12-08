package main

import (
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"gta6-spotify-companion/assets"
	"gta6-spotify-companion/audio"
	"gta6-spotify-companion/cover"
	"gta6-spotify-companion/elfldr"
	"gta6-spotify-companion/gui"
	"gta6-spotify-companion/spotify"
	"gta6-spotify-companion/vsp"
	"gta6-spotify-companion/winmedia"
)

func main() {
	ps5IP := flag.String("ps5", "", "PS5 LAN IP address (leave empty to launch one-click multilingual GUI)")
	vspPort := flag.Int("port", vsp.DefaultPort, "vi-spotify.elf TCP port on PS5")
	elfPort := flag.Int("elf-port", 9021, "PS5 elfldr TCP port")
	pushELF := flag.Bool("push", false, "Push vi-spotify.elf to PS5 elfldr (:9021) before connecting")
	elfPath := flag.String("elf", "", "Optional external path to vi-spotify.elf (defaults to built-in embedded ELF)")
	mode := flag.String("mode", "windows", "CLI run mode: windows | spotify | test | wav | push-only | shutdown")
	appFilter := flag.String("app-filter", "", "Preferred Windows SMTC app name substring (default: auto prefer Spotify)")
	wavPath := flag.String("wav", "", "Path to 16-bit PCM WAV file for -mode wav")
	coverPath := flag.String("cover", "", "Optional PNG/JPG cover image for -mode test/wav")
	autoPause := flag.Bool("auto-pause", true, "Auto-pause Spotify when leaving car / switching away from Custom station")
	romajiJP := flag.Bool("romaji-jp", true, "Convert Japanese kana to Romaji & JP kanji to Simplified Chinese for GTA VI wheel")
	deviceName := flag.String("device-name", "GTA VI Radio", "Spotify Connect device name")
	authType := flag.String("auth", "zeroconf", "Spotify auth mode: zeroconf | interactive | device_auth")
	librespotBin := flag.String("librespot", "", "Path to go-librespot.exe (auto-detected if empty)")
	dataDir := flag.String("data-dir", "", "Directory for Spotify credentials & config")
	noBrowser := flag.Bool("no-browser", false, "In GUI mode, start local server without auto-opening browser window")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *ps5IP == "" {
		if err := gui.Run(ctx, !*noBrowser); err != nil {
			log.Fatalf("[gui] %v", err)
		}
		return
	}

	if *pushELF || *mode == "push-only" {
		if *elfPath != "" {
			log.Printf("[elfldr] pushing %s to %s:%d ...", *elfPath, *ps5IP, *elfPort)
			if err := elfldr.PushELF(*ps5IP, *elfPort, *elfPath); err != nil {
				log.Fatalf("[elfldr] push failed: %v", err)
			}
		} else {
			log.Printf("[elfldr] pushing built-in vi-spotify.elf (%d bytes) to %s:%d ...", len(assets.ViSpotifyELF), *ps5IP, *elfPort)
			if err := elfldr.PushELFBytes(*ps5IP, *elfPort, assets.ViSpotifyELF); err != nil {
				log.Fatalf("[elfldr] push failed: %v", err)
			}
		}
		log.Printf("[elfldr] pushed successfully! Waiting 1.5s for vi-spotify.elf to bind :%d ...", *vspPort)
		if *mode == "push-only" {
			return
		}
		time.Sleep(1500 * time.Millisecond)
	}

	if *mode == "shutdown" {
		var client *vsp.Client
		client = vsp.NewClient(vsp.ClientConfig{
			Host:       *ps5IP,
			Port:       *vspPort,
			InitVolume: 0xFF,
			OnConnected: func(w vsp.Welcome) {
				log.Printf("[vsp] connected (gta_pid=%d), sending SHUTDOWN...", w.GTAPid)
				if err := client.SendShutdown(); err != nil {
					log.Printf("[vsp] shutdown send error: %v", err)
				}
				time.Sleep(150 * time.Millisecond)
				stop()
			},
		})
		go client.Run(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(4 * time.Second):
		}
		return
	}

	switch *mode {
	case "test":
		runTestMode(ctx, *ps5IP, *vspPort, *autoPause, *coverPath)
	case "wav":
		if *wavPath == "" {
			log.Fatalf("-wav <file.wav> is required for -mode wav")
		}
		runWavMode(ctx, *ps5IP, *vspPort, *autoPause, *wavPath, *coverPath)
	case "windows":
		runWindowsMode(ctx, *ps5IP, *vspPort, *autoPause, *appFilter, *romajiJP)
	case "spotify":
		runSpotifyMode(ctx, *ps5IP, *vspPort, *autoPause, *deviceName, *authType, *librespotBin, *dataDir)
	default:
		log.Fatalf("unknown mode %q (expected: windows | spotify | test | wav | push-only | shutdown)", *mode)
	}
}

func resolveFile(explicit, name string) string {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit
		}
		return ""
	}
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	candidates := []string{
		filepath.Join(".", name),
		filepath.Join(exeDir, name),
		filepath.Join(".", "dist", name),
		filepath.Join("..", "dist", name),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func logStatusPeriodically() func(vsp.Status) {
	var lastPrint time.Time
	return func(st vsp.Status) {
		if time.Since(lastPrint) < 5*time.Second {
			return
		}
		lastPrint = time.Now()
		log.Printf("[ps5-status] gta=%v ri=%v icon=%v listening=%v veh=%v paused=%v queued=%d stage=%d under=%d vol=%d%%",
			(st.Flags&vsp.FlagGTAFound) != 0,
			(st.Flags&vsp.FlagRIReady) != 0,
			(st.Flags&vsp.FlagIconReady) != 0,
			(st.Flags&vsp.FlagListening) != 0,
			(st.Flags&vsp.FlagInVehicle) != 0,
			(st.Flags&vsp.FlagUserPaused) != 0,
			st.QueuedFrames, st.StagingFrames, st.Underruns, st.Volume)
	}
}

func loadCoverOrDefault(path string) []byte {
	if path != "" {
		if rgba, err := cover.LoadFileAndResizeRGBA(path); err == nil {
			return rgba
		} else {
			log.Printf("[cover] failed to load %s (%v), using default Spotify icon", path, err)
		}
	}
	return cover.DefaultSpotifyIcon()
}

func runTestMode(ctx context.Context, host string, port int, autoPause bool, coverPath string) {
	var synth audio.SynthGenerator
	var trackIdx atomic.Int32
	var paused atomic.Bool
	var client *vsp.Client

	sendTrackMeta := func() {
		synth.SetTrack(int(trackIdx.Load()))
		title, artist := synth.TrackInfo()
		log.Printf("[test] track -> %s / %s", title, artist)
		_ = client.SendFlush()
		_ = client.SendMeta("Spotify Test", title, artist)
	}

	client = vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to PS5 (proto=%d gta_pid=%d vol=%d%%)", w.ProtoVer, w.GTAPid, w.Volume)
			_ = client.SendCover(loadCoverOrDefault(coverPath))
			sendTrackMeta()
		},
		OnCmd: func(cmd vsp.Cmd) {
			log.Printf("[ps5->pc] received cmd=%s arg=%d", vsp.CmdName(cmd.CmdID), cmd.Arg)
			switch cmd.CmdID {
			case vsp.CmdNext, vsp.CmdFolder:
				trackIdx.Add(1)
				sendTrackMeta()
			case vsp.CmdPrev:
				trackIdx.Add(-1)
				sendTrackMeta()
			case vsp.CmdPause, vsp.CmdAwayPause:
				paused.Store(true)
			case vsp.CmdResume, vsp.CmdAwayResume:
				paused.Store(false)
			}
		},
		OnStatus: logStatusPeriodically(),
	})

	go client.Run(ctx)

	const chunkFrames = 512 // 10.67 ms @ 48kHz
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
			pcm := synth.NextChunk(chunkFrames)
			_ = client.SendPCM(pcm)
		}
	}
}

func runWavMode(ctx context.Context, host string, port int, autoPause bool, wavPath, coverPath string) {
	f, err := os.Open(wavPath)
	if err != nil {
		log.Fatalf("open wav: %v", err)
	}
	defer f.Close()

	sampleRate, channels, dataOff, err := parseWavHeader(f)
	if err != nil {
		log.Fatalf("parse wav: %v", err)
	}
	log.Printf("[wav] %s: %d Hz, %d ch, 16-bit PCM", wavPath, sampleRate, channels)

	var paused atomic.Bool
	var client *vsp.Client
	title := filepath.Base(wavPath)

	client = vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to PS5 (gta_pid=%d vol=%d%%)", w.GTAPid, w.Volume)
			_ = client.SendCover(loadCoverOrDefault(coverPath))
			_ = client.SendMeta("Spotify WAV", title, "Local Stream")
		},
		OnCmd: func(cmd vsp.Cmd) {
			log.Printf("[ps5->pc] cmd=%s arg=%d", vsp.CmdName(cmd.CmdID), cmd.Arg)
			switch cmd.CmdID {
			case vsp.CmdPause, vsp.CmdAwayPause:
				paused.Store(true)
			case vsp.CmdResume, vsp.CmdAwayResume:
				paused.Store(false)
			case vsp.CmdNext, vsp.CmdPrev:
				_, _ = f.Seek(dataOff, io.SeekStart)
				_ = client.SendFlush()
			}
		},
		OnStatus: logStatusPeriodically(),
	})

	go client.Run(ctx)

	rs := audio.NewStereoResampler(sampleRate, audio.TargetSampleRate)
	buf := make([]byte, 2048*channels)
	for {
		if ctx.Err() != nil {
			return
		}
		if !client.IsConnected() || paused.Load() {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		st, ok := client.Status()
		if ok && st.QueuedFrames+st.StagingFrames > 16000 {
			time.Sleep(8 * time.Millisecond)
			continue
		}
		n, err := f.Read(buf)
		if n > 0 {
			stereo := toStereoS16(buf[:n], channels)
			pcm48 := rs.Process(stereo)
			if len(pcm48) > 0 {
				_ = client.SendPCM(pcm48)
			}
		}
		if err == io.EOF {
			_, _ = f.Seek(dataOff, io.SeekStart)
			continue
		}
		if err != nil {
			log.Printf("[wav] read error: %v", err)
			return
		}
		time.Sleep(8 * time.Millisecond)
	}
}

func runWindowsMode(ctx context.Context, host string, port int, autoPause bool, appFilter string, romajiJP bool) {
	var bridge *winmedia.Bridge
	client := vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to PS5 (gta_pid=%d vol=%d%%)", w.GTAPid, w.Volume)
		},
		OnCmd: func(cmd vsp.Cmd) {
			if bridge != nil {
				bridge.HandlePS5Cmd(cmd)
			}
		},
		OnStatus: logStatusPeriodically(),
	})

	bridge = winmedia.NewBridge(winmedia.BridgeConfig{
		AppFilter: appFilter,
		AutoPause: autoPause,
		RomajiJP:  romajiJP,
	}, client)

	go client.Run(ctx)
	if err := bridge.Run(ctx); err != nil {
		log.Fatalf("[windows] bridge error: %v", err)
	}
}

func runSpotifyMode(ctx context.Context, host string, port int, autoPause bool, deviceName, authType, librespotBin, dataDir string) {
	bin := resolveFile(librespotBin, "go-librespot.exe")
	if bin == "" {
		log.Fatalf("go-librespot.exe not found; build it with scripts/build-librespot.ps1 or pass -librespot <path>")
	}
	if dataDir == "" {
		exe, _ := os.Executable()
		dataDir = filepath.Join(filepath.Dir(exe), "spotify-data")
	}

	var bridge *spotify.Bridge
	client := vsp.NewClient(vsp.ClientConfig{
		Host:          host,
		Port:          port,
		AutoPauseAway: autoPause,
		InitVolume:    0xFF,
		OnConnected: func(w vsp.Welcome) {
			log.Printf("[vsp] connected to PS5 (gta_pid=%d vol=%d%%)", w.GTAPid, w.Volume)
		},
		OnCmd: func(cmd vsp.Cmd) {
			if bridge != nil {
				bridge.HandlePS5Cmd(cmd)
			}
		},
		OnStatus: logStatusPeriodically(),
	})

	bridge = spotify.NewBridge(spotify.BridgeConfig{
		LibrespotBin: bin,
		ConfigDir:    dataDir,
		DeviceName:   deviceName,
		AuthType:     authType,
		AutoPause:    autoPause,
	}, client)

	go client.Run(ctx)
	if err := bridge.Run(ctx); err != nil {
		log.Fatalf("[spotify] bridge error: %v", err)
	}
}

func parseWavHeader(f *os.File) (sampleRate, channels int, dataOff int64, err error) {
	hdr := make([]byte, 12)
	if _, err = io.ReadFull(f, hdr); err != nil {
		return
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		err = fmt.Errorf("not a RIFF/WAVE file")
		return
	}
	for {
		ch := make([]byte, 8)
		if _, err = io.ReadFull(f, ch); err != nil {
			return
		}
		id := string(ch[0:4])
		sz := int64(binary.LittleEndian.Uint32(ch[4:8]))
		if id == "fmt " {
			fmtBuf := make([]byte, sz)
			if _, err = io.ReadFull(f, fmtBuf); err != nil {
				return
			}
			if len(fmtBuf) < 16 {
				err = fmt.Errorf("short fmt chunk")
				return
			}
			audioFmt := binary.LittleEndian.Uint16(fmtBuf[0:2])
			channels = int(binary.LittleEndian.Uint16(fmtBuf[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(fmtBuf[4:8]))
			bits := binary.LittleEndian.Uint16(fmtBuf[14:16])
			if audioFmt != 1 || bits != 16 || (channels != 1 && channels != 2) {
				err = fmt.Errorf("unsupported WAV (need 16-bit PCM mono/stereo, got fmt=%d bits=%d ch=%d)", audioFmt, bits, channels)
				return
			}
		} else if id == "data" {
			dataOff, err = f.Seek(0, io.SeekCurrent)
			return
		} else {
			if _, err = f.Seek(sz, io.SeekCurrent); err != nil {
				return
			}
		}
	}
}

func toStereoS16(in []byte, channels int) []byte {
	if channels == 2 {
		return in[:len(in)-(len(in)%4)]
	}
	n := len(in) / 2
	out := make([]byte, n*4)
	for i := 0; i < n; i++ {
		out[i*4+0] = in[i*2+0]
		out[i*4+1] = in[i*2+1]
		out[i*4+2] = in[i*2+0]
		out[i*4+3] = in[i*2+1]
	}
	return out
}

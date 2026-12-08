//go:build windows

package winmedia

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type MediaInfo struct {
	App       string `json:"app"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Album     string `json:"album"`
	Status    string `json:"status"` // Playing | Paused | Stopped | ...
	ThumbB64  string `json:"thumb_b64,omitempty"`
}

// SMTCBridge runs a lightweight Windows PowerShell WinRT helper that reads
// GlobalSystemMediaTransportControls (Spotify Desktop / Browser / etc.) and
// dispatches Play/Pause/Next/Prev commands back to the active media session.
type SMTCBridge struct {
	appFilter string
	onUpdate  func(info MediaInfo, thumbBytes []byte)

	mu    sync.Mutex
	stdin io.WriteCloser
}

func NewSMTCBridge(appFilter string, onUpdate func(MediaInfo, []byte)) *SMTCBridge {
	return &SMTCBridge{
		appFilter: strings.ToLower(strings.TrimSpace(appFilter)),
		onUpdate:  onUpdate,
	}
}

func (s *SMTCBridge) SendCommand(cmd string) {
	s.mu.Lock()
	w := s.stdin
	s.mu.Unlock()
	if w == nil {
		return
	}
	_, _ = io.WriteString(w, cmd+"\n")
}

func (s *SMTCBridge) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		err := s.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		log.Printf("[smtc] helper exited (%v), restarting in 3s...", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

const smtcPowerShellScript = `
$ErrorActionPreference = 'SilentlyContinue'
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = $utf8NoBom
[Console]::InputEncoding  = $utf8NoBom
$OutputEncoding = $utf8NoBom
Add-Type -AssemblyName System.Runtime.WindowsRuntime

$asTaskGeneric = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation` + "`1" + `'
})[0]

function Await-Op($op, $resultType) {
    if ($null -eq $op) { return $null }
    $m = $asTaskGeneric.MakeGenericMethod($resultType)
    $t = $m.Invoke($null, @($op))
    $t.Wait(3000) | Out-Null
    if ($t.IsCompleted -and -not $t.IsFaulted) { return $t.Result }
    return $null
}

$mgrType = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager, Windows.Media.Control, ContentType=WindowsRuntime]
$propsType = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties, Windows.Media.Control, ContentType=WindowsRuntime]
$streamType = [Windows.Storage.Streams.IRandomAccessStreamWithContentType, Windows.Storage.Streams, ContentType=WindowsRuntime]
$boolType = [bool]

$mgr = Await-Op ($mgrType::RequestAsync()) $mgrType
if ($null -eq $mgr) {
    [Console]::Out.WriteLine('{"error":"SMTC RequestAsync failed"}')
    [Console]::Out.Flush()
    exit 1
}

$filter = $env:GTA6_SMTC_FILTER

function Pick-Session {
    $sessions = $mgr.GetSessions()
    if ($sessions -and $sessions.Count -gt 0) {
        if ($filter) {
            foreach ($s in $sessions) {
                if ($s.SourceAppUserModelId.ToLower().Contains($filter)) { return $s }
            }
        }
        foreach ($s in $sessions) {
            if ($s.SourceAppUserModelId.ToLower().Contains('spotify')) { return $s }
        }
        foreach ($s in $sessions) {
            $pi = $s.GetPlaybackInfo()
            if ($pi -and $pi.PlaybackStatus.ToString() -eq 'Playing') { return $s }
        }
        return $sessions[0]
    }
    return $mgr.GetCurrentSession()
}

function Read-ThumbB64($props) {
    try {
        if ($null -eq $props.Thumbnail) { return '' }
        $st = Await-Op ($props.Thumbnail.OpenReadAsync()) $streamType
        if ($null -eq $st) { return '' }
        $netStream = [System.IO.WindowsRuntimeStreamExtensions]::AsStreamForRead($st)
        $ms = New-Object System.IO.MemoryStream
        $netStream.CopyTo($ms)
        $netStream.Dispose()
        $st.Dispose()
        return [Convert]::ToBase64String($ms.ToArray())
    } catch {
        return ''
    }
}

# Non-blocking background command reader using dedicated .NET Runspace
$cmdQueue = New-Object 'System.Collections.Concurrent.ConcurrentQueue[string]'
$stdinClosed = [ref]$false
$psReader = [PowerShell]::Create()
[void]$psReader.AddScript({
    param($q, $closedRef)
    try {
        while ($true) {
            $l = [Console]::In.ReadLine()
            if ($null -eq $l) { break }
            $q.Enqueue($l)
        }
    } catch {}
    $closedRef.Value = $true
}).AddArgument($cmdQueue).AddArgument($stdinClosed)
$readerHandle = $psReader.BeginInvoke()

$lastKey = ''
$lastTrackKey = ''

while ($true) {
    $line = $null
    while ($cmdQueue.TryDequeue([ref]$line)) {
        $cmd = $line.Trim().ToLower()
        $sess = Pick-Session
        if ($sess) {
            switch ($cmd) {
                'next'   { Await-Op ($sess.TrySkipNextAsync()) $boolType | Out-Null }
                'prev'   { Await-Op ($sess.TrySkipPreviousAsync()) $boolType | Out-Null }
                'pause'  { Await-Op ($sess.TryPauseAsync()) $boolType | Out-Null }
                'resume' { Await-Op ($sess.TryPlayAsync()) $boolType | Out-Null }
            }
        }
    }
    if ($stdinClosed.Value) { exit 0 }

    $sess = Pick-Session
    if ($sess) {
        $props = Await-Op ($sess.TryGetMediaPropertiesAsync()) $propsType
        $pi = $sess.GetPlaybackInfo()
        $app = [string]$sess.SourceAppUserModelId
        $title = if ($props) { [string]$props.Title } else { '' }
        $artist = if ($props) { [string]$props.Artist } else { '' }
        $album = if ($props) { [string]$props.AlbumTitle } else { '' }
        $status = if ($pi) { $pi.PlaybackStatus.ToString() } else { 'Unknown' }

        $key = "$app|$title|$artist|$status"
        if ($key -ne $lastKey) {
            $lastKey = $key
            $trackKey = "$app|$title|$artist"
            $thumb = ''
            if ($trackKey -ne $lastTrackKey -and $title -ne '') {
                $lastTrackKey = $trackKey
                $thumb = Read-ThumbB64 $props
            }
            $obj = [ordered]@{
                app = $app
                title = $title
                artist = $artist
                album = $album
                status = $status
                thumb_b64 = $thumb
            }
            [Console]::Out.WriteLine(($obj | ConvertTo-Json -Compress))
            [Console]::Out.Flush()
        }
    }
    Start-Sleep -Milliseconds 300
}
`

func (s *SMTCBridge) runOnce(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", smtcPowerShellScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(cmd.Environ(), "GTA6_SMTC_FILTER="+s.appFilter)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	s.mu.Lock()
	s.stdin = stdin
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.stdin = nil
		s.mu.Unlock()
		_ = stdin.Close()
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var errCheck struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(line), &errCheck) == nil && errCheck.Error != "" {
			return fmt.Errorf("smtc script: %s", errCheck.Error)
		}
		var info MediaInfo
		if err := json.Unmarshal([]byte(line), &info); err != nil {
			continue
		}
		var thumb []byte
		if info.ThumbB64 != "" {
			if decoded, err := base64.StdEncoding.DecodeString(info.ThumbB64); err == nil {
				thumb = decoded
			}
			info.ThumbB64 = ""
		}
		if s.onUpdate != nil {
			s.onUpdate(info, thumb)
		}
	}
	return cmd.Wait()
}

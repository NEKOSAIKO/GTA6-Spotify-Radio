//go:build !windows

package winmedia

import (
	"context"
	"fmt"

	"gta6-spotify-companion/vsp"
)

type AudioDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

func ListRenderDevices() ([]AudioDevice, error) { return nil, nil }

type BridgeConfig struct {
	AppFilter     string
	DeviceID      string
	AutoPause     bool
	RomajiJP      bool
	GainPct       int
	OnTrackChange func(station, title, artist, app, status string, coverRGBA []byte)
}

type Bridge struct{}

func NewBridge(cfg BridgeConfig, client *vsp.Client) *Bridge { return &Bridge{} }
func (b *Bridge) SetGainPct(pct int)         {}
func (b *Bridge) SendMediaCmd(cmd string)    {}
func (b *Bridge) HandlePS5Cmd(cmd vsp.Cmd) {}
func (b *Bridge) Run(ctx context.Context) error {
	return fmt.Errorf("-mode windows is only supported on Windows")
}

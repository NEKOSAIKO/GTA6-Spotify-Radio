package vsp

import (
	"context"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type ClientConfig struct {
	Host          string
	Port          int
	AutoPauseAway bool
	InitVolume    uint8 // 0..100 or 0xFF to keep PS5 volume
	DialContext   func(ctx context.Context, network, addr string) (net.Conn, error)
	OnCmd         func(Cmd)
	OnConnected   func(Welcome)
	OnDisconnect  func(error)
	OnStatus      func(Status)
}

type Client struct {
	cfg ClientConfig

	mu      sync.Mutex
	conn    net.Conn
	seq     uint16
	lastSt  Status
	hasSt   bool
	stTime  time.Time
	lastSta struct {
		station, title, artist string
		hasMeta                bool
		cover                  []byte
	}

	connected atomic.Bool
}

func NewClient(cfg ClientConfig) *Client {
	if cfg.Port <= 0 {
		cfg.Port = DefaultPort
	}
	return &Client{cfg: cfg}
}

func (c *Client) IsConnected() bool {
	return c.connected.Load()
}

func (c *Client) Status() (Status, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSt, c.hasSt
}

func (c *Client) TotalBufferedFrames() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasSt || time.Since(c.stTime) > 2*time.Second {
		return 0
	}
	return c.lastSt.QueuedFrames + c.lastSt.StagingFrames
}

func (c *Client) Run(ctx context.Context) {
	backoff := 1 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.connectAndServe(ctx)
		c.connected.Store(false)
		if c.cfg.OnDisconnect != nil {
			c.cfg.OnDisconnect(err)
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("[vsp] disconnected (%v), retrying in %v...", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 5*time.Second {
			backoff += time.Second
		}
	}
}

func (c *Client) connectAndServe(ctx context.Context) error {
	addr := fmt.Sprintf("%s:%d", c.cfg.Host, c.cfg.Port)
	var conn net.Conn
	var err error
	if c.cfg.DialContext != nil {
		conn, err = c.cfg.DialContext(ctx, "tcp", addr)
	} else {
		d := net.Dialer{Timeout: 5 * time.Second, KeepAlive: 10 * time.Second}
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}

	c.mu.Lock()
	c.conn = conn
	c.hasSt = false
	meta := c.lastSta
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
		}
		c.mu.Unlock()
		_ = conn.Close()
	}()

	// Cancel reader when ctx closes
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	autoPause := uint8(0)
	if c.cfg.AutoPauseAway {
		autoPause = 1
	}
	hello := Hello{
		ProtoVer:      ProtoVer,
		InitVol:       c.cfg.InitVolume,
		AutoPauseAway: autoPause,
	}
	if err := c.send(TypeHello, EncodeHello(hello)); err != nil {
		return err
	}
	c.connected.Store(true)

	// Re-send cached metadata and cover upon reconnect
	if meta.hasMeta {
		_ = c.SendMeta(meta.station, meta.title, meta.artist)
	}
	if len(meta.cover) == CoverBytes {
		_ = c.SendCover(meta.cover)
	}

	for {
		hdr, payload, err := ReadFrame(conn)
		if err != nil {
			return err
		}
		switch hdr.Type {
		case TypeWelcome:
			if w, err := DecodeWelcome(payload); err == nil {
				if c.cfg.OnConnected != nil {
					c.cfg.OnConnected(w)
				}
			}
		case TypeCmd:
			if cmd, err := DecodeCmd(payload); err == nil {
				if c.cfg.OnCmd != nil {
					c.cfg.OnCmd(cmd)
				}
			}
		case TypeStatus:
			if st, err := DecodeStatus(payload); err == nil {
				c.mu.Lock()
				c.lastSt = st
				c.hasSt = true
				c.stTime = time.Now()
				c.mu.Unlock()
				if c.cfg.OnStatus != nil {
					c.cfg.OnStatus(st)
				}
			}
		case TypeLog:
			if len(payload) > 0 {
				log.Printf("[ps5-log] %s", string(payload))
			}
		case TypePong:
			// heartbeat ack
		}
	}
}

func (c *Client) send(pktType uint8, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return net.ErrClosed
	}
	c.seq++
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return WriteFrame(c.conn, pktType, c.seq, payload)
}

func (c *Client) SendPCM(pcm48k []byte) error {
	// Split into chunks <= 8192 bytes (2048 frames = ~42 ms)
	const chunkBytes = 2048 // 512 frames = ~10.67 ms
	for off := 0; off < len(pcm48k); off += chunkBytes {
		end := off + chunkBytes
		if end > len(pcm48k) {
			end = len(pcm48k)
		}
		if err := c.send(TypePCM, pcm48k[off:end]); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) SendFlush() error {
	return c.send(TypeFlush, nil)
}

func (c *Client) SendMeta(station, title, artist string) error {
	c.mu.Lock()
	c.lastSta.station = station
	c.lastSta.title = title
	c.lastSta.artist = artist
	c.lastSta.hasMeta = true
	c.mu.Unlock()
	return c.send(TypeMeta, EncodeMeta(station, title, artist))
}

func (c *Client) SendCover(rgba []byte) error {
	if len(rgba) != CoverBytes {
		return fmt.Errorf("cover must be %d bytes, got %d", CoverBytes, len(rgba))
	}
	cp := make([]byte, CoverBytes)
	copy(cp, rgba)
	c.mu.Lock()
	c.lastSta.cover = cp
	c.mu.Unlock()
	return c.send(TypeCover, cp)
}

func (c *Client) SendPlayState(state uint8) error {
	return c.send(TypePlayState, []byte{state})
}

func (c *Client) SendVolume(vol uint8) error {
	if vol > 100 {
		vol = 100
	}
	return c.send(TypeSetVol, []byte{vol})
}

func (c *Client) SendShutdown() error {
	return c.send(TypeShutdown, nil)
}

package vsp

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	meta := EncodeMeta("Spotify", "Blinding Lights", "The Weeknd")
	if err := WriteFrame(&buf, TypeMeta, 7, meta); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	hdr, body, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if hdr.Magic != Magic || hdr.Type != TypeMeta || hdr.Seq != 7 {
		t.Fatalf("unexpected header: %+v", hdr)
	}
	if !bytes.Equal(body, meta) {
		t.Fatalf("payload mismatch")
	}
}

func TestClientLoopbackWithMockPS5(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	gotPCM := make(chan int, 1)
	gotMeta := make(chan []byte, 1)
	gotCmd := make(chan Cmd, 1)

	// Mock PS5 vi-spotify.elf server over in-memory pipe
	go func() {
		defer serverConn.Close()

		h, _, err := ReadFrame(serverConn)
		if err != nil || h.Type != TypeHello {
			return
		}
		_ = WriteFrame(serverConn, TypeWelcome, 1, make([]byte, 24))
		cmdPayload := []byte{CmdNext, 0, 0, 0, 0, 0, 0, 0}
		_ = WriteFrame(serverConn, TypeCmd, 2, cmdPayload)

		for {
			h, body, err := ReadFrame(serverConn)
			if err != nil {
				return
			}
			switch h.Type {
			case TypeMeta:
				gotMeta <- body
			case TypePCM:
				gotPCM <- len(body)
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	connected := make(chan struct{})
	client := NewClient(ClientConfig{
		Host:       "127.0.0.1",
		Port:       DefaultPort,
		InitVolume: 80,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return clientConn, nil
		},
		OnConnected: func(w Welcome) {
			close(connected)
		},
		OnCmd: func(c Cmd) {
			gotCmd <- c
		},
	})
	go client.Run(ctx)

	select {
	case <-connected:
	case <-ctx.Done():
		t.Fatal("timed out waiting for connect")
	}

	if err := client.SendMeta("Spotify", "Test Song", "Test Artist"); err != nil {
		t.Fatalf("SendMeta: %v", err)
	}
	if err := client.SendPCM(make([]byte, 2048)); err != nil {
		t.Fatalf("SendPCM: %v", err)
	}

	select {
	case c := <-gotCmd:
		if c.CmdID != CmdNext {
			t.Fatalf("expected CmdNext, got %d", c.CmdID)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for CmdNext")
	}

	select {
	case m := <-gotMeta:
		if !bytes.Contains(m, []byte("Test Song")) {
			t.Fatalf("unexpected meta: %q", string(m))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for meta")
	}

	select {
	case n := <-gotPCM:
		if n != 2048 {
			t.Fatalf("expected 2048 PCM bytes, got %d", n)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for PCM")
	}
}

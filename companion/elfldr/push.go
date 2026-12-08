package elfldr

import (
	"fmt"
	"net"
	"os"
	"time"
)

// PushELF sends a PS5 ELF payload file to ps5-payload-elfldr (default TCP port 9021).
func PushELF(host string, port int, elfPath string) error {
	data, err := os.ReadFile(elfPath)
	if err != nil {
		return fmt.Errorf("read elf %s: %w", elfPath, err)
	}
	return PushELFBytes(host, port, data)
}

// PushELFBytes sends raw ELF bytes to ps5-payload-elfldr (default TCP port 9021).
func PushELFBytes(host string, port int, data []byte) error {
	if port <= 0 {
		port = 9021
	}
	if len(data) < 4 || string(data[:4]) != "\x7fELF" {
		return fmt.Errorf("invalid ELF payload (len=%d)", len(data))
	}

	addr := fmt.Sprintf("%s:%d", host, port)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return fmt.Errorf("connect elfldr %s: %w", addr, err)
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))

	written := 0
	for written < len(data) {
		n, err := conn.Write(data[written:])
		if err != nil {
			return fmt.Errorf("write elf to %s (wrote %d/%d): %w", addr, written, len(data), err)
		}
		written += n
	}
	return nil
}

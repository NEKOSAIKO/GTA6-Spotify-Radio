//go:build windows

package output

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

func openWindowsPipeTarget(target string, waitForReader bool) (io.WriteCloser, error) {
	if target == "" || target == "-" || strings.EqualFold(target, "stdout") {
		return os.Stdout, nil
	}

	if strings.HasPrefix(target, "tcp://") {
		addr := strings.TrimPrefix(target, "tcp://")
		deadline := time.Now().Add(30 * time.Second)
		for {
			conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
			if err == nil {
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.SetNoDelay(true)
				}
				return conn, nil
			}
			if !waitForReader || time.Now().After(deadline) {
				return nil, fmt.Errorf("failed to connect tcp pipe %s: %w", addr, err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}

	f, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to open pipe %s: %w", target, err)
	}
	return f, nil
}

func newPipeOutput(opts *NewOutputOptions) (Output, error) {
	out := &pipeOutput{
		reader:         opts.Reader,
		volume:         opts.InitialVolume,
		err:            make(chan error, 2),
		externalVolume: opts.ExternalVolume,
		volumeUpdate:   opts.VolumeUpdate,
	}
	out.cond = sync.NewCond(&out.lock)

	var err error
	out.transform, err = newPipeTransform(opts.OutputPipeFormat)
	if err != nil {
		return nil, err
	}

	out.file, err = openWindowsPipeTarget(opts.OutputPipe, opts.OutputPipeWaitForReader)
	if err != nil {
		return nil, err
	}

	go out.outputLoop()
	return out, nil
}

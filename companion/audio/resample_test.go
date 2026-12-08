package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestResampler44100To48000(t *testing.T) {
	rs := NewStereoResampler(44100, 48000)
	// Generate 0.1s of 440Hz sine wave at 44100 Hz
	inFrames := 4410
	in := make([]byte, inFrames*4)
	for i := 0; i < inFrames; i++ {
		v := int16(math.Sin(2*math.Pi*440.0*float64(i)/44100.0) * 20000)
		binary.LittleEndian.PutUint16(in[i*4:i*4+2], uint16(v))
		binary.LittleEndian.PutUint16(in[i*4+2:i*4+4], uint16(v))
	}

	out := rs.Process(in)
	outFrames := len(out) / 4
	// Expect roughly 4800 frames (minus 4 priming frames)
	if outFrames < 4780 || outFrames > 4810 {
		t.Fatalf("unexpected resampled frame count: %d (expected ~4796)", outFrames)
	}
}

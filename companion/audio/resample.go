package audio

import (
	"encoding/binary"
	"math"
)

const TargetSampleRate = 48000

// StereoResampler resamples interleaved S16LE stereo PCM from any input rate to 48000 Hz S16LE stereo
// using Catmull-Rom cubic interpolation for clean audio quality with minimal CPU overhead.
type StereoResampler struct {
	inRate  int
	outRate int
	ratio   float64 // inRate / outRate
	frac    float64
	histL   [4]float64
	histR   [4]float64
	primed  int
}

func NewStereoResampler(inRate, outRate int) *StereoResampler {
	if inRate <= 0 {
		inRate = 44100
	}
	if outRate <= 0 {
		outRate = TargetSampleRate
	}
	return &StereoResampler{
		inRate:  inRate,
		outRate: outRate,
		ratio:   float64(inRate) / float64(outRate),
	}
}

func (r *StereoResampler) Reset(inRate int) {
	if inRate > 0 {
		r.inRate = inRate
		r.ratio = float64(inRate) / float64(r.outRate)
	}
	r.frac = 0
	r.histL = [4]float64{}
	r.histR = [4]float64{}
	r.primed = 0
}

func cubic(y0, y1, y2, y3, t float64) float64 {
	a0 := -0.5*y0 + 1.5*y1 - 1.5*y2 + 0.5*y3
	a1 := y0 - 2.5*y1 + 2.0*y2 - 0.5*y3
	a2 := -0.5*y0 + 0.5*y2
	a3 := y1
	return ((a0*t+a1)*t+a2)*t + a3
}

func clampS16(v float64) int16 {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(math.Round(v))
}

// Process converts interleaved S16LE stereo input bytes into 48000 Hz S16LE stereo output bytes.
func (r *StereoResampler) Process(inPCM []byte) []byte {
	nFrames := len(inPCM) / 4
	if nFrames == 0 {
		return nil
	}
	if r.inRate == r.outRate {
		out := make([]byte, nFrames*4)
		copy(out, inPCM[:nFrames*4])
		return out
	}

	estOut := int(float64(nFrames)/r.ratio) + 16
	out := make([]byte, 0, estOut*4)
	var sampleBuf [4]byte

	for i := 0; i < nFrames; i++ {
		l := float64(int16(binary.LittleEndian.Uint16(inPCM[i*4 : i*4+2])))
		rr := float64(int16(binary.LittleEndian.Uint16(inPCM[i*4+2 : i*4+4])))

		r.histL[0], r.histL[1], r.histL[2], r.histL[3] = r.histL[1], r.histL[2], r.histL[3], l
		r.histR[0], r.histR[1], r.histR[2], r.histR[3] = r.histR[1], r.histR[2], r.histR[3], rr
		if r.primed < 4 {
			r.primed++
			continue
		}

		for r.frac < 1.0 {
			ol := clampS16(cubic(r.histL[0], r.histL[1], r.histL[2], r.histL[3], r.frac))
			or := clampS16(cubic(r.histR[0], r.histR[1], r.histR[2], r.histR[3], r.frac))
			binary.LittleEndian.PutUint16(sampleBuf[0:2], uint16(ol))
			binary.LittleEndian.PutUint16(sampleBuf[2:4], uint16(or))
			out = append(out, sampleBuf[:]...)
			r.frac += r.ratio
		}
		r.frac -= 1.0
	}
	return out
}

// SynthGenerator produces a gentle synth chord loop (48kHz S16LE stereo) for Phase 1 testing.
type SynthGenerator struct {
	sampleIdx uint64
	trackIdx  int
}

func (g *SynthGenerator) SetTrack(idx int) {
	g.trackIdx = ((idx % 3) + 3) % 3
	g.sampleIdx = 0
}

func (g *SynthGenerator) TrackInfo() (title, artist string) {
	switch g.trackIdx {
	case 0:
		return "Vice City Neon (Test 1)", "GTA VI Radio Synth"
	case 1:
		return "Leonida Sunset (Test 2)", "GTA VI Radio Synth"
	default:
		return "Ocean Beach Cruise (Test 3)", "GTA VI Radio Synth"
	}
}

func (g *SynthGenerator) NextChunk(frames int) []byte {
	chords := [3][3]float64{
		{220.0, 261.63, 329.63}, // Am
		{174.61, 220.0, 261.63}, // F
		{196.0, 246.94, 293.66}, // G
	}
	freqs := chords[g.trackIdx]
	out := make([]byte, frames*4)
	for i := 0; i < frames; i++ {
		t := float64(g.sampleIdx) / float64(TargetSampleRate)
		beat := math.Mod(t, 0.5)
		env := math.Exp(-beat * 5.0)
		bass := math.Sin(2 * math.Pi * (freqs[0] * 0.5) * t)
		pad := 0.35*math.Sin(2*math.Pi*freqs[0]*t) +
			0.30*math.Sin(2*math.Pi*freqs[1]*t) +
			0.25*math.Sin(2*math.Pi*freqs[2]*t)
		valL := (0.28*pad + 0.22*bass*env) * 26000.0
		valR := (0.28*pad + 0.22*bass*env*0.92) * 26000.0
		binary.LittleEndian.PutUint16(out[i*4:i*4+2], uint16(clampS16(valL)))
		binary.LittleEndian.PutUint16(out[i*4+2:i*4+4], uint16(clampS16(valR)))
		g.sampleIdx++
	}
	return out
}

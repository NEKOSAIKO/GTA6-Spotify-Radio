package cover

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"time"

	"gta6-spotify-companion/assets"
)

const (
	Size       = 128
	TotalBytes = Size * Size * 4
)

var httpClient = &http.Client{Timeout: 10 * time.Second}

// FetchAndResizeRGBA downloads an image URL (JPG/PNG), center-crops to square,
// and box-averages down to 128x128 RGBA8888 (65536 bytes).
func FetchAndResizeRGBA(url string) ([]byte, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cover http status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return DecodeAndResizeRGBA(data)
}

func LoadFileAndResizeRGBA(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecodeAndResizeRGBA(data)
}

func DecodeAndResizeRGBA(data []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 {
		return nil, fmt.Errorf("invalid image dims %dx%d", w, h)
	}
	s := w
	if h < s {
		s = h
	}
	x0 := b.Min.X + (w-s)/2
	y0 := b.Min.Y + (h-s)/2

	out := make([]byte, TotalBytes)
	for y := 0; y < Size; y++ {
		sy0 := y0 + y*s/Size
		sy1 := y0 + (y+1)*s/Size
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < Size; x++ {
			sx0 := x0 + x*s/Size
			sx1 := x0 + (x+1)*s/Size
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var ar, ag, ab, aa, cnt uint64
			for yy := sy0; yy < sy1 && yy < b.Max.Y; yy++ {
				for xx := sx0; xx < sx1 && xx < b.Max.X; xx++ {
					cr, cg, cb, ca := img.At(xx, yy).RGBA()
					ar += uint64(cr >> 8)
					ag += uint64(cg >> 8)
					ab += uint64(cb >> 8)
					aa += uint64(ca >> 8)
					cnt++
				}
			}
			off := (y*Size + x) * 4
			if cnt > 0 {
				out[off+0] = byte(ar / cnt)
				out[off+1] = byte(ag / cnt)
				out[off+2] = byte(ab / cnt)
				out[off+3] = byte(aa / cnt)
			}
		}
	}
	return out, nil
}

// DefaultSpotifyIcon returns the embedded 128x128 Vice City Spotify Disco Ball RGBA icon.
func DefaultSpotifyIcon() []byte {
	if len(assets.SpotifyIconPNG) > 0 {
		if img, _, err := image.Decode(bytes.NewReader(assets.SpotifyIconPNG)); err == nil {
			b := img.Bounds()
			if b.Dx() == Size && b.Dy() == Size {
				out := make([]byte, TotalBytes)
				for y := 0; y < Size; y++ {
					for x := 0; x < Size; x++ {
						c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
						off := (y*Size + x) * 4
						out[off+0] = c.R
						out[off+1] = c.G
						out[off+2] = c.B
						out[off+3] = c.A
					}
				}
				return out
			}
			if rgba, err := DecodeAndResizeRGBA(assets.SpotifyIconPNG); err == nil {
				return rgba
			}
		}
	}
	out := make([]byte, TotalBytes)
	const cx, cy = 63.5, 63.5
	const radius = 58.0

	for y := 0; y < Size; y++ {
		for x := 0; x < Size; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			off := (y*Size + x) * 4

			if dist > radius {
				// Transparent outside circle
				continue
			}
			// Anti-aliased edge
			alpha := 1.0
			if dist > radius-1.5 {
				alpha = (radius - dist) / 1.5
			}
			// Spotify green #1DB954
			r, g, b := uint8(0x1D), uint8(0xB9), uint8(0x54)

			// Draw 3 dark soundwave arcs inside circle
			for idx, arc := range []struct {
				cyOff, rad, thick, maxAngle float64
			}{
				{42.0, 62.0, 4.4, 0.56},
				{46.0, 50.0, 3.8, 0.52},
				{50.0, 38.0, 3.3, 0.46},
			} {
				_ = idx
				adx := dx + 2.0
				ady := dy - arc.cyOff
				ad := math.Hypot(adx, ady)
				ang := math.Atan2(adx, -ady) // 0 is straight up
				if math.Abs(ad-arc.rad) <= arc.thick && math.Abs(ang) <= arc.maxAngle {
					r, g, b = 0x12, 0x12, 0x12
				}
			}

			out[off+0] = r
			out[off+1] = g
			out[off+2] = b
			out[off+3] = uint8(math.Round(alpha * 255.0))
		}
	}
	return out
}

// CircleMaskRGBA frames a 128x128 RGBA album cover inside a clean anti-aliased
// circle with a subtle Spotify-green (#1DB954) outer ring so it fits GTA VI's
// circular radio wheel emblem slot cleanly.
func CircleMaskRGBA(src []byte) []byte {
	if len(src) != TotalBytes {
		return src
	}
	out := make([]byte, TotalBytes)
	const cx, cy = 63.5, 63.5
	const outerR = 59.0
	const innerR = 55.5

	for y := 0; y < Size; y++ {
		for x := 0; x < Size; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			off := (y*Size + x) * 4
			if dist > outerR {
				continue
			}
			alpha := 1.0
			if dist > outerR-1.5 {
				alpha = (outerR - dist) / 1.5
			}
			if dist >= innerR {
				// Subtle Spotify green border ring (#1DB954)
				out[off+0] = 0x1D
				out[off+1] = 0xB9
				out[off+2] = 0x54
				out[off+3] = uint8(math.Round(alpha * 255.0))
			} else {
				out[off+0] = src[off+0]
				out[off+1] = src[off+1]
				out[off+2] = src[off+2]
				out[off+3] = uint8(math.Round(float64(src[off+3]) * alpha))
			}
		}
	}
	return out
}

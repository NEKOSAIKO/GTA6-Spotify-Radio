//go:build windows

package winmedia

import (
	"context"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"gta6-spotify-companion/audio"
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

const (
	clsctxAll = 0x17

	eRender           = 0
	eConsole          = 0
	deviceStateActive = 0x00000001
	stgmRead          = 0
	vtLPWSTR          = 31

	audclntShareModeShared           = 0
	audclntStreamFlagsLoopback       = 0x00020000
	audclntStreamFlagsSrcDefaultQual = 0x08000000
	audclntStreamFlagsAutoconvertPCM = 0x80000000

	audclntBufferFlagsSilent  = 0x2
	audclntEDeviceInvalidated = 0x88890004

	waveFormatPCM           = 1
	waveFormatIEEEFloat     = 3
	waveFormatTagExtensible = 0xFFFE

	coinitMultiThreaded = 0x0
)

type propertyKey struct {
	FmtID guid
	PID   uint32
}

type propVariant struct {
	VT        uint16
	Reserved1 uint16
	Reserved2 uint16
	Reserved3 uint16
	Val       uintptr
	Extra     uintptr
}

type AudioDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

var (
	clsidMMDeviceEnumerator = guid{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidIMMDeviceEnumerator  = guid{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidIAudioClient         = guid{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidIAudioCaptureClient  = guid{0xc8adbd64, 0xe71e, 0x48a0, [8]byte{0xa4, 0xde, 0x18, 0x5c, 0x39, 0x5c, 0xd3, 0x17}}

	pkeyDeviceFriendlyName = propertyKey{
		FmtID: guid{0xa45c254e, 0xdf1c, 0x4efd, [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}},
		PID:   14,
	}

	ksSubtypePCM       = guid{0x00000001, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	ksSubtypeIEEEFloat = guid{0x00000003, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}

	modOle32             = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")
	procPropVariantClear = modOle32.NewProc("PropVariantClear")
)

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	CbSize         uint16
}

type waveFormatExtensible struct {
	Format      waveFormatEx
	ValidBits   uint16
	ChannelMask uint32
	SubFormat   guid
}

type comObj struct {
	vtbl *uintptr
}

func (o *comObj) vtblEntry(index uintptr) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(o.vtbl), index*unsafe.Sizeof(uintptr(0))))
}

func (o *comObj) release() {
	if o == nil {
		return
	}
	_, _, _ = syscall.SyscallN(o.vtblEntry(2), uintptr(unsafe.Pointer(o)))
}

func hrErr(name string, hr uintptr) error {
	code := uint32(hr)
	if code == 0 || code == 1 {
		return nil
	}
	return fmt.Errorf("%s failed: HRESULT 0x%08x", name, code)
}

func utf16PtrToString(p uintptr) string {
	if p == 0 {
		return ""
	}
	var u16 []uint16
	for i := uintptr(0); i < 512; i++ {
		ch := *(*uint16)(unsafe.Add(unsafe.Pointer(p), i*2))
		if ch == 0 {
			break
		}
		u16 = append(u16, ch)
	}
	return syscall.UTF16ToString(u16)
}

func getDeviceID(dev *comObj) string {
	var idPtr uintptr
	hr, _, _ := syscall.SyscallN(dev.vtblEntry(5), uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(&idPtr)))
	if uint32(hr) != 0 || idPtr == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(idPtr)
	return utf16PtrToString(idPtr)
}

func getDeviceName(dev *comObj) string {
	var store *comObj
	hr, _, _ := syscall.SyscallN(dev.vtblEntry(4), uintptr(unsafe.Pointer(dev)), stgmRead, uintptr(unsafe.Pointer(&store)))
	if uint32(hr) != 0 || store == nil {
		return ""
	}
	defer store.release()

	var pv propVariant
	// IPropertyStore::GetValue (vtbl slot 5)
	hr, _, _ = syscall.SyscallN(store.vtblEntry(5), uintptr(unsafe.Pointer(store)), uintptr(unsafe.Pointer(&pkeyDeviceFriendlyName)), uintptr(unsafe.Pointer(&pv)))
	if uint32(hr) != 0 {
		return ""
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
	if pv.VT == vtLPWSTR && pv.Val != 0 {
		return utf16PtrToString(pv.Val)
	}
	return ""
}

// ListRenderDevices enumerates all active Windows audio playback endpoints
// so users can capture an unused/virtual silent device (e.g. VB-Cable or silent HDMI monitor)
// while keeping their main PC speakers silent.
func ListRenderDevices() ([]AudioDevice, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitMultiThreaded)
	if uint32(hr) != 0 && uint32(hr) != 1 && uint32(hr) != 0x80010106 {
		return nil, hrErr("CoInitializeEx", hr)
	}
	if uint32(hr) == 0 || uint32(hr) == 1 {
		defer procCoUninitialize.Call()
	}

	var enumerator *comObj
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumerator)),
	)
	if err := hrErr("CoCreateInstance(MMDeviceEnumerator)", hr); err != nil {
		return nil, err
	}
	defer enumerator.release()

	var defID string
	var defDev *comObj
	hr, _, _ = syscall.SyscallN(enumerator.vtblEntry(4), uintptr(unsafe.Pointer(enumerator)), eRender, eConsole, uintptr(unsafe.Pointer(&defDev)))
	if uint32(hr) == 0 && defDev != nil {
		defID = getDeviceID(defDev)
		defDev.release()
	}

	// IMMDeviceEnumerator::EnumAudioEndpoints (vtbl slot 3)
	var coll *comObj
	hr, _, _ = syscall.SyscallN(enumerator.vtblEntry(3), uintptr(unsafe.Pointer(enumerator)), eRender, deviceStateActive, uintptr(unsafe.Pointer(&coll)))
	if err := hrErr("EnumAudioEndpoints", hr); err != nil {
		return nil, err
	}
	defer coll.release()

	var count uint32
	hr, _, _ = syscall.SyscallN(coll.vtblEntry(3), uintptr(unsafe.Pointer(coll)), uintptr(unsafe.Pointer(&count)))
	if err := hrErr("IMMDeviceCollection::GetCount", hr); err != nil {
		return nil, err
	}

	out := make([]AudioDevice, 0, count)
	for i := uint32(0); i < count; i++ {
		var dev *comObj
		hr, _, _ = syscall.SyscallN(coll.vtblEntry(4), uintptr(unsafe.Pointer(coll)), uintptr(i), uintptr(unsafe.Pointer(&dev)))
		if uint32(hr) != 0 || dev == nil {
			continue
		}
		id := getDeviceID(dev)
		name := getDeviceName(dev)
		dev.release()
		if id == "" {
			continue
		}
		if name == "" {
			name = id
		}
		out = append(out, AudioDevice{
			ID:        id,
			Name:      name,
			IsDefault: id == defID,
		})
	}
	return out, nil
}

// CaptureLoopback captures Windows playback audio via WASAPI Loopback
// (from deviceID if non-empty, otherwise the default playback device)
// and invokes onPCM with 48000 Hz S16LE Stereo PCM chunks until ctx is cancelled.
func CaptureLoopback(ctx context.Context, deviceID string, onPCM func(pcm48k []byte)) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := captureOnce(ctx, deviceID, onPCM)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("[wasapi] capture restarted (%v), retrying in 1.5s...", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

func captureOnce(ctx context.Context, deviceID string, onPCM func(pcm48k []byte)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitMultiThreaded)
	// Ignore RPC_E_CHANGED_MODE (0x80010106)
	if uint32(hr) != 0 && uint32(hr) != 1 && uint32(hr) != 0x80010106 {
		return hrErr("CoInitializeEx", hr)
	}
	if uint32(hr) == 0 || uint32(hr) == 1 {
		defer procCoUninitialize.Call()
	}

	var enumerator *comObj
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumerator)),
	)
	if err := hrErr("CoCreateInstance(MMDeviceEnumerator)", hr); err != nil {
		return err
	}
	defer enumerator.release()

	var device *comObj
	if deviceID != "" {
		// IMMDeviceEnumerator::GetDevice (vtbl slot 5)
		u16, err := syscall.UTF16PtrFromString(deviceID)
		if err == nil {
			hr, _, _ = syscall.SyscallN(
				enumerator.vtblEntry(5),
				uintptr(unsafe.Pointer(enumerator)),
				uintptr(unsafe.Pointer(u16)),
				uintptr(unsafe.Pointer(&device)),
			)
			if uint32(hr) != 0 || device == nil {
				log.Printf("[wasapi] selected device unavailable (hr=0x%08x), falling back to default speaker", uint32(hr))
				device = nil
			}
		}
	}
	if device == nil {
		// IMMDeviceEnumerator::GetDefaultAudioEndpoint (vtbl slot 4)
		hr, _, _ = syscall.SyscallN(
			enumerator.vtblEntry(4),
			uintptr(unsafe.Pointer(enumerator)),
			eRender,
			eConsole,
			uintptr(unsafe.Pointer(&device)),
		)
		if err := hrErr("GetDefaultAudioEndpoint", hr); err != nil {
			return err
		}
	}
	defer device.release()
	if devName := getDeviceName(device); devName != "" {
		log.Printf("[wasapi] capturing device: %s", devName)
	}

	// IMMDevice::Activate (vtbl slot 3)
	var audioClient *comObj
	hr, _, _ = syscall.SyscallN(
		device.vtblEntry(3),
		uintptr(unsafe.Pointer(device)),
		uintptr(unsafe.Pointer(&iidIAudioClient)),
		clsctxAll,
		0,
		uintptr(unsafe.Pointer(&audioClient)),
	)
	if err := hrErr("IMMDevice::Activate(IAudioClient)", hr); err != nil {
		return err
	}
	defer audioClient.release()

	// First try direct 48kHz S16LE Stereo via WASAPI autoconvert; fallback to native mix format
	wantFmt := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       2,
		SamplesPerSec:  audio.TargetSampleRate,
		AvgBytesPerSec: audio.TargetSampleRate * 4,
		BlockAlign:     4,
		BitsPerSample:  16,
		CbSize:         0,
	}

	const hnsBuffer = 100 * 10000 // 100 ms in 100-ns units
	direct48k := false
	var mixFmt *waveFormatEx
	var isFloat bool
	var inRate, inCh, inBits int

	// IAudioClient::Initialize (vtbl slot 3)
	hr, _, _ = syscall.SyscallN(
		audioClient.vtblEntry(3),
		uintptr(unsafe.Pointer(audioClient)),
		audclntShareModeShared,
		audclntStreamFlagsLoopback|audclntStreamFlagsAutoconvertPCM|audclntStreamFlagsSrcDefaultQual,
		hnsBuffer,
		0,
		uintptr(unsafe.Pointer(&wantFmt)),
		0,
	)
	if uint32(hr) == 0 {
		direct48k = true
		inRate = audio.TargetSampleRate
		inCh = 2
		inBits = 16
		log.Printf("[wasapi] loopback initialized directly at 48000 Hz 16-bit Stereo (AUTOCONVERTPCM)")
	} else {
		// Fallback: query native mix format via IAudioClient::GetMixFormat (vtbl slot 8)
		hr, _, _ = syscall.SyscallN(
			audioClient.vtblEntry(8),
			uintptr(unsafe.Pointer(audioClient)),
			uintptr(unsafe.Pointer(&mixFmt)),
		)
		if err := hrErr("IAudioClient::GetMixFormat", hr); err != nil {
			return err
		}
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(mixFmt)))

		inRate = int(mixFmt.SamplesPerSec)
		inCh = int(mixFmt.Channels)
		inBits = int(mixFmt.BitsPerSample)
		if mixFmt.FormatTag == waveFormatIEEEFloat {
			isFloat = true
		} else if mixFmt.FormatTag == waveFormatTagExtensible && mixFmt.CbSize >= 22 {
			ext := (*waveFormatExtensible)(unsafe.Pointer(mixFmt))
			isFloat = ext.SubFormat == ksSubtypeIEEEFloat
		}

		hr, _, _ = syscall.SyscallN(
			audioClient.vtblEntry(3),
			uintptr(unsafe.Pointer(audioClient)),
			audclntShareModeShared,
			audclntStreamFlagsLoopback,
			hnsBuffer,
			0,
			uintptr(unsafe.Pointer(mixFmt)),
			0,
		)
		if err := hrErr("IAudioClient::Initialize(fallback loopback)", hr); err != nil {
			return err
		}
		log.Printf("[wasapi] loopback initialized in native mix format: %d Hz, %d ch, %d-bit (float=%v)",
			inRate, inCh, inBits, isFloat)
	}

	// IAudioClient::GetService(IID_IAudioCaptureClient) (vtbl slot 14)
	var captureClient *comObj
	hr, _, _ = syscall.SyscallN(
		audioClient.vtblEntry(14),
		uintptr(unsafe.Pointer(audioClient)),
		uintptr(unsafe.Pointer(&iidIAudioCaptureClient)),
		uintptr(unsafe.Pointer(&captureClient)),
	)
	if err := hrErr("IAudioClient::GetService(IAudioCaptureClient)", hr); err != nil {
		return err
	}
	defer captureClient.release()

	// IAudioClient::Start (vtbl slot 10)
	hr, _, _ = syscall.SyscallN(audioClient.vtblEntry(10), uintptr(unsafe.Pointer(audioClient)))
	if err := hrErr("IAudioClient::Start", hr); err != nil {
		return err
	}
	defer syscall.SyscallN(audioClient.vtblEntry(11), uintptr(unsafe.Pointer(audioClient))) // Stop

	rs := audio.NewStereoResampler(inRate, audio.TargetSampleRate)
	bytesPerFrame := inCh * (inBits / 8)
	if bytesPerFrame <= 0 {
		bytesPerFrame = 4
	}

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// IAudioCaptureClient::GetNextPacketSize (vtbl slot 5)
		var packetFrames uint32
		hr, _, _ = syscall.SyscallN(
			captureClient.vtblEntry(5),
			uintptr(unsafe.Pointer(captureClient)),
			uintptr(unsafe.Pointer(&packetFrames)),
		)
		if uint32(hr) == audclntEDeviceInvalidated {
			return fmt.Errorf("audio output device changed")
		}
		if err := hrErr("GetNextPacketSize", hr); err != nil {
			return err
		}

		if packetFrames == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}

		for packetFrames > 0 {
			var dataPtr uintptr
			var numFrames uint32
			var flags uint32
			var devPos uint64
			var qpcPos uint64

			// IAudioCaptureClient::GetBuffer (vtbl slot 3)
			hr, _, _ = syscall.SyscallN(
				captureClient.vtblEntry(3),
				uintptr(unsafe.Pointer(captureClient)),
				uintptr(unsafe.Pointer(&dataPtr)),
				uintptr(unsafe.Pointer(&numFrames)),
				uintptr(unsafe.Pointer(&flags)),
				uintptr(unsafe.Pointer(&devPos)),
				uintptr(unsafe.Pointer(&qpcPos)),
			)
			if uint32(hr) == audclntEDeviceInvalidated {
				return fmt.Errorf("audio output device changed")
			}
			if err := hrErr("GetBuffer", hr); err != nil {
				return err
			}

			if numFrames > 0 && (flags&audclntBufferFlagsSilent) == 0 && dataPtr != 0 {
				rawLen := int(numFrames) * bytesPerFrame
				rawSlice := unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), rawLen)
				var pcm48 []byte
				if direct48k {
					pcm48 = make([]byte, rawLen)
					copy(pcm48, rawSlice)
				} else {
					stereo16 := convertToStereoS16(rawSlice, int(numFrames), inCh, inBits, isFloat)
					pcm48 = rs.Process(stereo16)
				}
				if len(pcm48) > 0 {
					onPCM(pcm48)
				}
			}

			// IAudioCaptureClient::ReleaseBuffer (vtbl slot 4)
			hr, _, _ = syscall.SyscallN(
				captureClient.vtblEntry(4),
				uintptr(unsafe.Pointer(captureClient)),
				uintptr(numFrames),
			)
			if err := hrErr("ReleaseBuffer", hr); err != nil {
				return err
			}

			// Next packet
			hr, _, _ = syscall.SyscallN(
				captureClient.vtblEntry(5),
				uintptr(unsafe.Pointer(captureClient)),
				uintptr(unsafe.Pointer(&packetFrames)),
			)
			if err := hrErr("GetNextPacketSize", hr); err != nil {
				return err
			}
		}
	}
}

func convertToStereoS16(in []byte, frames, channels, bits int, isFloat bool) []byte {
	out := make([]byte, frames*4)
	bps := bits / 8
	stride := channels * bps

	clamp := func(f float32) int16 {
		if f > 1.0 {
			f = 1.0
		} else if f < -1.0 {
			f = -1.0
		}
		v := math.Round(float64(f) * 32767.0)
		if v > 32767 {
			return 32767
		}
		if v < -32768 {
			return -32768
		}
		return int16(v)
	}

	for i := 0; i < frames; i++ {
		base := i * stride
		var l, r int16
		if isFloat && bits == 32 {
			lf := math.Float32frombits(binary.LittleEndian.Uint32(in[base : base+4]))
			rf := lf
			if channels >= 2 {
				rf = math.Float32frombits(binary.LittleEndian.Uint32(in[base+4 : base+8]))
			}
			l = clamp(lf)
			r = clamp(rf)
		} else if bits == 16 {
			l = int16(binary.LittleEndian.Uint16(in[base : base+2]))
			r = l
			if channels >= 2 {
				r = int16(binary.LittleEndian.Uint16(in[base+2 : base+4]))
			}
		} else if bits == 32 && !isFloat {
			l = int16(int32(binary.LittleEndian.Uint32(in[base:base+4])) >> 16)
			r = l
			if channels >= 2 {
				r = int16(int32(binary.LittleEndian.Uint32(in[base+4:base+8])) >> 16)
			}
		}
		binary.LittleEndian.PutUint16(out[i*4:i*4+2], uint16(l))
		binary.LittleEndian.PutUint16(out[i*4+2:i*4+4], uint16(r))
	}
	return out
}

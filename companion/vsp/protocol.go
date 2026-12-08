package vsp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	Magic             uint32 = 0x31505356 // "VSP1" little-endian
	ProtoVer          uint32 = 1
	ExpectedPS5AppVer uint32 = 0x00010202 // v1.2.2 (crash-free persistent Spotify wheel icon)
	DefaultPort              = 9125
	MaxPayload  uint32 = 131072
	CoverBytes         = 128 * 128 * 4 // 65536 bytes

	// Companion -> PS5
	TypeHello     uint8 = 0x01
	TypePCM       uint8 = 0x02
	TypeFlush     uint8 = 0x03
	TypeMeta      uint8 = 0x04
	TypeCover     uint8 = 0x05
	TypePlayState uint8 = 0x06
	TypeSetVol    uint8 = 0x07
	TypePing      uint8 = 0x08
	TypeShutdown  uint8 = 0x0F

	// PS5 -> Companion
	TypeWelcome uint8 = 0x81
	TypeCmd     uint8 = 0x82
	TypeStatus  uint8 = 0x83
	TypeLog     uint8 = 0x84
	TypePong    uint8 = 0x88

	// VSP_CMD ids
	CmdNext       uint8 = 1
	CmdPrev       uint8 = 2
	CmdPause      uint8 = 3
	CmdResume     uint8 = 4
	CmdVol        uint8 = 5
	CmdFolder     uint8 = 6
	CmdAwayPause  uint8 = 7
	CmdAwayResume uint8 = 8

	// VSP_STATUS flags
	FlagGTAFound   uint32 = 1 << 0
	FlagRIReady    uint32 = 1 << 1
	FlagIconReady  uint32 = 1 << 2
	FlagListening  uint32 = 1 << 3
	FlagInVehicle  uint32 = 1 << 4
	FlagUserPaused uint32 = 1 << 5
)

type Header struct {
	Magic uint32
	Type  uint8
	Flags uint8
	Seq   uint16
	Len   uint32
}

type Hello struct {
	ProtoVer      uint32
	Flags         uint32
	InitVol       uint8 // 0..100 or 0xFF = keep PS5 volume
	AutoPauseAway uint8 // 0 or 1
	Reserved      [6]uint8
}

type Welcome struct {
	ProtoVer uint32
	AppVer   uint32
	GTAPid   int32
	Flags    uint32
	Volume   uint8
	Reserved [7]uint8
}

type Cmd struct {
	CmdID    uint8
	Reserved [3]uint8
	Arg      int32
}

type Status struct {
	Flags         uint32
	QueuedFrames  uint32
	StagingFrames uint32
	RPos          uint32
	WPos          uint32
	Underruns     uint32
	Volume        uint8
	Reserved      [7]uint8
}

func CmdName(id uint8) string {
	switch id {
	case CmdNext:
		return "NEXT"
	case CmdPrev:
		return "PREV"
	case CmdPause:
		return "PAUSE"
	case CmdResume:
		return "RESUME"
	case CmdVol:
		return "VOL"
	case CmdFolder:
		return "FOLDER"
	case CmdAwayPause:
		return "AWAY_PAUSE"
	case CmdAwayResume:
		return "AWAY_RESUME"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", id)
	}
}

func WriteFrame(w io.Writer, pktType uint8, seq uint16, payload []byte) error {
	if uint32(len(payload)) > MaxPayload {
		return fmt.Errorf("vsp payload too large: %d", len(payload))
	}
	var hdr [12]byte
	binary.LittleEndian.PutUint32(hdr[0:4], Magic)
	hdr[4] = pktType
	hdr[5] = 0
	binary.LittleEndian.PutUint16(hdr[6:8], seq)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func ReadFrame(r io.Reader) (Header, []byte, error) {
	var hdrBuf [12]byte
	if _, err := io.ReadFull(r, hdrBuf[:]); err != nil {
		return Header{}, nil, err
	}
	h := Header{
		Magic: binary.LittleEndian.Uint32(hdrBuf[0:4]),
		Type:  hdrBuf[4],
		Flags: hdrBuf[5],
		Seq:   binary.LittleEndian.Uint16(hdrBuf[6:8]),
		Len:   binary.LittleEndian.Uint32(hdrBuf[8:12]),
	}
	if h.Magic != Magic {
		return Header{}, nil, fmt.Errorf("bad vsp magic: 0x%08x", h.Magic)
	}
	if h.Len > MaxPayload {
		return Header{}, nil, fmt.Errorf("vsp frame too large: %d", h.Len)
	}
	var payload []byte
	if h.Len > 0 {
		payload = make([]byte, h.Len)
		if _, err := io.ReadFull(r, payload); err != nil {
			return Header{}, nil, err
		}
	}
	return h, payload, nil
}

func EncodeHello(h Hello) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, h)
	return b.Bytes()
}

func DecodeWelcome(b []byte) (Welcome, error) {
	var w Welcome
	if len(b) < 24 {
		return w, errors.New("short welcome")
	}
	err := binary.Read(bytes.NewReader(b), binary.LittleEndian, &w)
	return w, err
}

func DecodeCmd(b []byte) (Cmd, error) {
	var c Cmd
	if len(b) < 8 {
		return c, errors.New("short cmd")
	}
	err := binary.Read(bytes.NewReader(b), binary.LittleEndian, &c)
	return c, err
}

func DecodeStatus(b []byte) (Status, error) {
	var s Status
	if len(b) < 32 {
		return s, errors.New("short status")
	}
	err := binary.Read(bytes.NewReader(b), binary.LittleEndian, &s)
	return s, err
}

func EncodeMeta(station, title, artist string) []byte {
	var b bytes.Buffer
	b.WriteString(station)
	b.WriteByte(0)
	b.WriteString(title)
	b.WriteByte(0)
	b.WriteString(artist)
	b.WriteByte(0)
	out := b.Bytes()
	if len(out) > 512 {
		out = out[:512]
		out[511] = 0
	}
	return out
}

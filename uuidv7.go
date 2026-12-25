package main

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"time"
)

// uuidV7Generator produces RFC 9562 compliant, monotonically increasing UUID version 7 strings.
// It uses a buffered crypto/rand reader to avoid per-UUID syscall overhead.
type uuidV7Generator struct {
	randBuf *bufio.Reader
	lastMS  int64
	seq     uint16
	raw     [16]byte
	rnd     [10]byte
	out     [36]byte
}

func newUUIDv7Generator() *uuidV7Generator {
	g := &uuidV7Generator{
		randBuf: bufio.NewReaderSize(rand.Reader, 64*1024),
	}
	g.out[8] = '-'
	g.out[13] = '-'
	g.out[18] = '-'
	g.out[23] = '-'
	return g
}

func (g *uuidV7Generator) Next() (string, error) {
	nowMS := time.Now().UnixMilli()

	// Fill 10 random bytes: 2 bytes optionally used for initial seq seed + 8 bytes for rand_b.
	if _, err := io.ReadFull(g.randBuf, g.rnd[:]); err != nil {
		return "", fmt.Errorf("baca entropi UUIDv7: %w", err)
	}

	if nowMS > g.lastMS {
		g.lastMS = nowMS
		// Seed 11-bit counter (top bit 0) so at least 2048 monotonic IDs fit before overflow.
		g.seq = binary.BigEndian.Uint16(g.rnd[:2]) & 0x07FF
	} else {
		g.seq++
		if g.seq > 0x0FFF {
			g.lastMS++
			g.seq = 0
		}
	}

	// 48-bit Unix timestamp in milliseconds (big-endian).
	ms := uint64(g.lastMS)
	g.raw[0] = byte(ms >> 40)
	g.raw[1] = byte(ms >> 32)
	g.raw[2] = byte(ms >> 24)
	g.raw[3] = byte(ms >> 16)
	g.raw[4] = byte(ms >> 8)
	g.raw[5] = byte(ms)

	// 4-bit version (0b0111) + 12-bit monotonic counter (rand_a).
	g.raw[6] = 0x70 | byte((g.seq>>8)&0x0F)
	g.raw[7] = byte(g.seq)

	// 2-bit variant (0b10) + 62-bit random (rand_b).
	copy(g.raw[8:16], g.rnd[2:10])
	g.raw[8] = (g.raw[8] & 0x3F) | 0x80

	hex.Encode(g.out[0:8], g.raw[0:4])
	hex.Encode(g.out[9:13], g.raw[4:6])
	hex.Encode(g.out[14:18], g.raw[6:8])
	hex.Encode(g.out[19:23], g.raw[8:10])
	hex.Encode(g.out[24:36], g.raw[10:16])

	return string(g.out[:]), nil
}

package mt

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"math/bits"
)

// Ogg uses the IEEE CRC polynomial with the most significant bit first,
// an initial value of zero and no final complement.
var mediaOggCRC = func() (table [256]uint32) {
	for i := range table {
		table[i] = bits.Reverse32(crc32.IEEETable[bits.Reverse8(byte(i))])
	}
	return table
}()

func validMediaPage(page []byte) bool {
	var sum uint32
	for i, b := range page {
		if i >= 22 && i < 26 {
			b = 0 // The checksum field itself is zeroed for the calculation.
		}
		sum = sum<<8 ^ mediaOggCRC[byte(sum>>24)^b]
	}
	return sum == binary.LittleEndian.Uint32(page[22:])
}

// Ogg Opus granule positions count 48 kHz samples, including the decoder's
// pre-skip. Walk the container page by page.
// Zero means the container is incomplete, unsupported or has no audio.
func mediaOpusSeconds(data []byte) int {
	var serial uint32
	var skip uint64
	var packets int
	var continued bool
	for seq := uint32(0); len(data) >= 27; seq++ {
		flags, segments := data[5], int(data[26])
		header := 27 + segments
		if string(data[:5]) != "OggS\x00" || flags & ^byte(7) != 0 || header > len(data) ||
			(flags&1 != 0) != continued || binary.LittleEndian.Uint32(data[18:]) != seq {
			return 0
		}
		end := header
		for _, size := range data[27:header] {
			end += int(size)
			continued = size == 255
			if !continued {
				packets++
			}
		}
		if end > len(data) || !validMediaPage(data[:end]) {
			return 0
		}
		body := data[header:end]
		stream := binary.LittleEndian.Uint32(data[14:])
		if seq == 0 {
			if flags != 2 || segments != 1 || len(body) != 19 || string(body[:9]) != "OpusHead\x01" ||
				(body[9] != 1 && body[9] != 2) || body[18] != 0 {
				return 0
			}
			serial = stream
			skip = uint64(binary.LittleEndian.Uint16(body[10:]))
		} else if stream != serial || flags&2 != 0 || (seq == 1 && !bytes.HasPrefix(body, []byte("OpusTags"))) {
			return 0
		}
		if flags&4 != 0 {
			last := binary.LittleEndian.Uint64(data[6:])
			if end != len(data) || packets < 3 || continued || last <= skip || last-skip > 24*60*60*48000 {
				return 0
			}
			return int((last - skip + 47999) / 48000)
		}
		data = data[end:]
	}
	return 0
}

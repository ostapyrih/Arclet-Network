package main

import (
	"bytes"
	"compress/flate"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"strings"
	"time"
)

const maxPackage = (4 << 20) + 4096

func companionTitle(title string) string {
	title = strings.TrimSpace(strings.ToValidUTF8(title, "\uFFFD"))
	if len(title) > 128 {
		return ""
	}
	for _, c := range title {
		if c < 32 || c == 127 {
			return ""
		}
	}
	return title
}

func suiteTitle(p []byte) string {
	// Only called after suite validates the J2P header. AJSL name[32] starts at byte 32.
	return companionTitle(string(bytes.SplitN(p[32:64], []byte{0}, 2)[0]))
}

// Match apps/j2me/cache.h. Never accept a client-selected game path or ID.
func suite(p []byte) string {
	u := binary.LittleEndian.Uint32
	if len(p) < 128 || len(p) > maxPackage || string(p[:4]) != "J2PK" || u(p[4:]) != 1 ||
		int(u(p[8:])) != len(p) || u(p[12:]) != 1 || string(p[16:20]) != "AJSL" || u(p[20:]) != 1 ||
		p[63] != 0 || p[95] != 0 || u(p[116:]) > 1 {
		return ""
	}
	size := int(u(p[24:]))
	if size < 104 || size > 4<<20 {
		return ""
	}
	crc := crc32.NewIEEE()
	rest := p[128:]
	for pos := 0; pos < size; pos += 8192 {
		if len(rest) < 4 {
			return ""
		}
		n := int(u(rest))
		want := min(8192, size-pos)
		if n == 0 || n > want || n > len(rest)-4 {
			return ""
		}
		block := rest[4 : 4+n]
		rest = rest[4+n:]
		if n < want {
			r := flate.NewReader(bytes.NewReader(block))
			decoded, err := io.ReadAll(io.LimitReader(r, int64(want+1)))
			r.Close()
			if err != nil || len(decoded) != want {
				return ""
			}
			block = decoded
		}
		if pos == 0 && (string(block[:4]) != "AJ2I" || u(block[4:]) != 1 || int(u(block[8:])) != size) {
			return ""
		}
		crc.Write(block)
	}
	if len(rest) != 0 || crc.Sum32() != u(p[28:]) {
		return ""
	}
	if u(p[116:]) == 1 {
		return "java-" + hex.EncodeToString(p[120:128])
	}
	id := u(p[112:])
	if id == 0 {
		id = u(p[28:])
	}
	return fmt.Sprintf("java-%08x", id)
}

func expirePackages(db *sql.DB) {
	for {
		if _, err := db.Exec(`UPDATE commands SET state='failed',detail='expired'
   WHERE (package IS NOT NULL OR operation='test' AND state IN ('queued','running')) AND expires<=now()`); err != nil {
			log.Print("Java ME cleanup failed")
		}
		time.Sleep(time.Minute)
	}
}

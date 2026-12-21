package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The .arcb contract of Arclet-SDK arclet_sdk/bundle.py: stored ZIP entries in
// one canonical byte form. The server checks that form and the declared facts;
// the isolated build worker repeats the whole check with the SDK itself.
const (
	sourceFormat    = 1
	sourceRecipe    = "arclet-sdk"
	sourceIndex     = "arcb.json"
	sourceMaxFiles  = 2048
	sourceMaxBytes  = 32 << 20
	sourceBlobLimit = 36 << 20 // sources plus names, headers and the index
)

type sourceError string

func (e sourceError) Error() string { return string(e) }

const invalidSource sourceError = "This is not a valid .arcb source package. Make it with arclet bundle or Studio."

var sourceVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$`)
var sdkPayload = regexp.MustCompile(`^[0-9a-f]{64}$`)

type sourcePackage struct {
	Game, SDK, Digest string
	Version           int
	Declarations      []draftDeclaration
}

type sourceHead struct {
	Format  int    `json:"format"`
	Recipe  string `json:"recipe"`
	ID      string `json:"id"`
	Version string `json:"version"`
	SDK     struct {
		Version string `json:"version"`
		SHA256  string `json:"sha256"`
	} `json:"sdk"`
}

func packVersion(text string) (int, bool) {
	m := sourceVersion.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	packed := 0
	for _, part := range m[1:] {
		n, _ := strconv.Atoi(part)
		if n > 255 {
			return 0, false
		}
		packed = packed<<8 | n
	}
	return packed, packed != 0
}

func versionText(v int) string { return fmt.Sprintf("%d.%d.%d", v>>16, v>>8&255, v&255) }

func portableSourceName(name string) bool {
	if name == "" || len(name) > 240 || !utf8.ValidString(name) || strings.ContainsAny(name, `<>:"|?*\`) ||
		strings.ContainsFunc(name, func(r rune) bool { return r < 32 || r == 127 }) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

// encodeSource writes the only accepted byte form (Python zipfile, ZIP_STORED).
func encodeSource(head sourceHead, files map[string][]byte) []byte {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var index strings.Builder
	fmt.Fprintf(&index, `{"format":%d,"recipe":"%s","id":"%s","version":"%s","sdk":{"version":"%s","sha256":"%s"},"files":{`,
		sourceFormat, sourceRecipe, head.ID, head.Version, head.SDK.Version, head.SDK.SHA256)
	for i, name := range names {
		if i > 0 {
			index.WriteByte(',')
		}
		fmt.Fprintf(&index, `"%s":"%x"`, name, sha256.Sum256(files[name]))
	}
	index.WriteString("}}")

	var out, central bytes.Buffer
	add := func(name string, data []byte) {
		flags := uint16(0)
		if strings.ContainsFunc(name, func(r rune) bool { return r > 127 }) {
			flags = 0x800
		}
		// Shared by both headers: version 20, flags, stored, 1980-01-01, sizes.
		common := make([]byte, 26)
		le.PutUint16(common, 20)
		le.PutUint16(common[2:], flags)
		le.PutUint16(common[8:], 0x21)
		le.PutUint32(common[10:], crc32.ChecksumIEEE(data))
		le.PutUint32(common[14:], uint32(len(data)))
		le.PutUint32(common[18:], uint32(len(data)))
		le.PutUint16(common[22:], uint16(len(name)))
		tail := make([]byte, 14) // comment, disk, attributes, offset
		le.PutUint32(tail[6:], 0o100644<<16)
		le.PutUint32(tail[10:], uint32(out.Len()))
		central.WriteString("PK\x01\x02\x14\x03")
		central.Write(common)
		central.Write(tail)
		central.WriteString(name)
		out.WriteString("PK\x03\x04")
		out.Write(common)
		out.WriteString(name)
		out.Write(data)
	}
	add(sourceIndex, []byte(index.String()))
	for _, name := range names {
		add(name, files[name])
	}
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	le.PutUint16(end[8:], uint16(len(names)+1))
	le.PutUint16(end[10:], uint16(len(names)+1))
	le.PutUint32(end[12:], uint32(central.Len()))
	le.PutUint32(end[16:], uint32(out.Len()))
	out.Write(central.Bytes())
	out.Write(end)
	return out.Bytes()
}

func readSourcePackage(blob []byte) (sourcePackage, error) {
	var out sourcePackage
	if len(blob) > sourceBlobLimit {
		return out, invalidSource
	}
	archive, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil || len(archive.File) < 2 || len(archive.File) > sourceMaxFiles+1 {
		return out, invalidSource
	}
	files, total := make(map[string][]byte, len(archive.File)), uint64(0)
	for _, entry := range archive.File {
		total += entry.UncompressedSize64
		if entry.Method != zip.Store || entry.UncompressedSize64 > uint64(len(blob)) || total > uint64(len(blob)) || files[entry.Name] != nil {
			return out, invalidSource
		}
		r, err := entry.Open()
		if err != nil {
			return out, invalidSource
		}
		data := make([]byte, entry.UncompressedSize64)
		_, err = io.ReadFull(r, data)
		if err == nil {
			// Reading past the end is what verifies the checksum.
			if n, e := r.Read(make([]byte, 1)); n != 0 || e != io.EOF {
				err = invalidSource
			}
		}
		r.Close()
		if err != nil || entry.Name != sourceIndex && !portableSourceName(entry.Name) {
			return out, invalidSource
		}
		files[entry.Name] = data
	}
	var head sourceHead
	if json.Unmarshal(files[sourceIndex], &head) != nil || head.Format != sourceFormat || head.Recipe != sourceRecipe ||
		!projectID.MatchString(head.ID) || !sdkVersion.MatchString(head.SDK.Version) || !sdkPayload.MatchString(head.SDK.SHA256) {
		return out, invalidSource
	}
	version, ok := packVersion(head.Version)
	if !ok {
		return out, sourceError("Set a nonzero game version in game.json, with numbers up to 255, for example 1.0.0.")
	}
	if total-uint64(len(files[sourceIndex])) > sourceMaxBytes {
		return out, invalidSource
	}
	delete(files, sourceIndex)
	if !bytes.Equal(encodeSource(head, files), blob) {
		return out, invalidSource
	}
	var meta struct {
		ID, Version, SDK string
		Kind             *string
		Achievements     []draftDeclaration
	}
	if err := json.Unmarshal(files["game.json"], &meta); err != nil {
		return out, sourceError("game.json in the source package is not valid.")
	}
	if meta.ID != head.ID || meta.Version != head.Version || meta.SDK != head.SDK.Version {
		return out, sourceError("The source package index does not match its game.json.")
	}
	if meta.Kind != nil && *meta.Kind != "game" {
		return out, sourceError("Only ordinary games can be published here.")
	}
	declarations, err := sourceAchievements(meta.Achievements)
	if err != nil {
		return out, err
	}
	return sourcePackage{Game: head.ID, SDK: head.SDK.Version, Version: version,
		Digest: hashHex(blob), Declarations: declarations}, nil
}

func hashHex(blob []byte) string {
	sum := sha512.Sum512(blob)
	return hex.EncodeToString(sum[:])
}

func sourceAchievements(entries []draftDeclaration) ([]draftDeclaration, error) {
	invalid := sourceError("game.json has an invalid or duplicate achievement.")
	if len(entries) > awardDraftLimit {
		return nil, invalid
	}
	out := append([]draftDeclaration{}, entries...)
	for i := range out {
		if out[i].Goal == 0 {
			out[i].Goal = 1
		}
		a := out[i]
		if !awardCode.MatchString(a.Code) || a.Goal < 1 || strings.TrimSpace(a.Title) == "" || len(a.Title) > 48 ||
			strings.ContainsFunc(a.Title, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return nil, invalid
		}
	}
	slices.SortFunc(out, func(a, b draftDeclaration) int { return strings.Compare(a.Code, b.Code) })
	for i := 1; i < len(out); i++ {
		if out[i].Code == out[i-1].Code {
			return nil, invalid
		}
	}
	return out, nil
}

var errReleaseConflict = errors.New("This version was already uploaded with different sources. Raise the version in game.json and upload again.")

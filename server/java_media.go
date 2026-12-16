package main

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
)

const javaIconBytes = 256
const maxJavaCover = 256 << 10
const maxJavaCoverDimension = 512
const maxJavaMediaPerConsole = 64
const maxJavaImport = maxPackage + javaIconBytes + maxJavaCover + 8192

var javaSuiteID = regexp.MustCompile(`^java-([0-9a-f]{8}|[0-9a-f]{16})$`)
var errJavaMediaCapacity = errors.New("private Java media limit reached")
var errJavaImportSize = errors.New("Java import too large")
var errJavaImportFormat = errors.New("invalid Java import media")

// on multipart, read at most three bounded fields into memory and never create
// temporary files. Raw octet-stream remains the original J2P wire format.
func readJavaImport(w http.ResponseWriter, r *http.Request, boundary string, in *request) error {
	if boundary == "" {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPackage))
		if err != nil {
			return errJavaImportSize
		}
		in.payload = data
		return nil
	}
	reader := multipart.NewReader(http.MaxBytesReader(w, r.Body, maxJavaImport), boundary)
	for fields := 0; ; fields++ {
		part, err := reader.NextPart()
		if err == io.EOF {
			if len(in.payload) == 0 {
				return errJavaImportFormat
			}
			return nil
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errJavaImportSize
		}
		if err != nil || fields >= 3 {
			return errJavaImportFormat
		}
		var field *[]byte
		var limit int
		switch part.FormName() {
		case "package":
			field, limit = &in.payload, maxPackage
		case "icon":
			field, limit = &in.javaIcon, javaIconBytes
		case "cover":
			field, limit = &in.javaCover, maxJavaCover
		default:
			return errJavaImportFormat
		}
		if *field != nil {
			return errJavaImportFormat
		}
		data, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
		if len(data) > limit || errors.As(err, &tooLarge) {
			return errJavaImportSize
		}
		if err != nil || len(data) == 0 || part.FormName() == "icon" && len(data) != javaIconBytes {
			return errJavaImportFormat
		}
		if part.FormName() == "cover" {
			data, err = safeJavaCover(data)
			if err != nil {
				return err
			}
		}
		*field = data
	}
}

func safeJavaCover(input []byte) ([]byte, error) {
	header, format, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || format != "jpeg" && format != "png" || header.Width < 1 || header.Height < 1 ||
		header.Width > maxJavaCoverDimension || header.Height > maxJavaCoverDimension {
		return nil, errJavaImportFormat
	}
	img, _, err := image.Decode(bytes.NewReader(input))
	if err != nil {
		return nil, errJavaImportFormat
	}
	// Strip metadata and trailing data before persisting/serving the cover.
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 82}); err != nil {
		return nil, errJavaImportFormat
	}
	if out.Len() > maxJavaCover {
		return nil, errJavaImportSize
	}
	return out.Bytes(), nil
}

func javaCoverHTTP(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := developerAccount(w, r, db) // requires the browser's own Arclet ID session and no cross-site use
		if !ok {
			return
		}
		console, err := strconv.ParseInt(r.URL.Query().Get("console"), 10, 64)
		game := r.URL.Query().Get("game")
		if err != nil || console < 1 || !javaSuiteID.MatchString(game) {
			http.NotFound(w, r)
			return
		}
		var cover []byte
		err = db.QueryRowContext(r.Context(), `SELECT m.cover
 FROM java_private_media m JOIN consoles c USING(device) JOIN profile_links l USING(device)
 WHERE c.number=$1 AND c.owner_id=$2 AND l.account_id=$2 AND m.owner_id=$2 AND m.game=$3
 AND c.games ? m.game AND m.cover IS NOT NULL`, console, uid, game).Scan(&cover)
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Write(cover)
	}
}

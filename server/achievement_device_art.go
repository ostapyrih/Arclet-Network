package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
)

const awardMonoPixels = 16
const awardColorPixels = 32

// Same fixed 16 colors as Arclet OS's system canvas (kBase16).
var awardPalette = [16][3]int{
	{0, 0, 0}, {29, 43, 83}, {126, 37, 83}, {0, 135, 81}, {171, 82, 54}, {95, 87, 79}, {194, 195, 199}, {255, 241, 232},
	{255, 0, 77}, {255, 163, 0}, {255, 236, 39}, {0, 228, 54}, {41, 173, 255}, {131, 118, 156}, {255, 119, 168}, {255, 204, 170},
}

// Box sample over black, with alpha premultiplied by Go's RGBA contract.
func awardSample(img image.Image, n, x, y int) (int, int, int) {
	b := img.Bounds()
	x0, x1 := b.Min.X+x*b.Dx()/n, b.Min.X+(x+1)*b.Dx()/n
	y0, y1 := b.Min.Y+y*b.Dy()/n, b.Min.Y+(y+1)*b.Dy()/n
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	var r, g, bl, count int
	for sy := y0; sy < y1; sy++ {
		for sx := x0; sx < x1; sx++ {
			rr, gg, bb, _ := img.At(sx, sy).RGBA()
			r += int(rr >> 8)
			g += int(gg >> 8)
			bl += int(bb >> 8)
			count++
		}
	}
	return r / count, g / count, bl / count
}

func makeAwardDeviceArt(raw []byte) ([]byte, []byte, error) {
	// Only normalized owner-uploaded PNG rows enter this converter.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Width != cfg.Height || cfg.Width > 256 {
		return nil, nil, errDenied
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	mono, color := make([]byte, 32), make([]byte, 512)
	// Adapt to dark pixel art while keeping an all-black icon black.
	luma := [256]int{}
	maxLuma := 0
	for i := range luma {
		r, g, b := awardSample(img, awardMonoPixels, i%awardMonoPixels, i/awardMonoPixels)
		v := (77*r + 150*g + 29*b) >> 8
		luma[i] = v
		if v > maxLuma {
			maxLuma = v
		}
	}
	if maxLuma > 0 {
		for i, v := range luma {
			if v > (maxLuma+1)/2 || v == maxLuma {
				mono[i/8] |= 1 << uint(7-i%8)
			}
		}
	}
	for i := 0; i < awardColorPixels*awardColorPixels; i++ {
		r, g, b := awardSample(img, awardColorPixels, i%awardColorPixels, i/awardColorPixels)
		nearest, dist := 0, 1<<30
		for j, p := range awardPalette {
			dr, dg, db := r-p[0], g-p[1], b-p[2]
			if d := dr*dr + dg*dg + db*db; d < dist {
				nearest, dist = j, d
			}
		}
		color[i/2] |= byte(nearest) << uint(4*(1-i%2))
	}
	return mono, color, nil
}

func storeAwardDeviceArt(ctx context.Context, tx *sql.Tx, game string) error {
	return updateAwardDeviceArt(ctx, tx, "developer_published_achievement_presentation", "project", game)
}

func updateAwardDeviceArt(ctx context.Context, tx *sql.Tx, table, key string, id any) error {
	// Read one bounded original at a time; don't keep a release's originals in RAM.
	rows, err := tx.QueryContext(ctx, `SELECT code FROM `+table+` WHERE `+key+`=$1 AND icon IS NOT NULL`, id)
	if err != nil {
		return err
	}
	var codes []string
	for rows.Next() {
		var code string
		if err = rows.Scan(&code); err != nil {
			rows.Close()
			return err
		}
		codes = append(codes, code)
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, code := range codes {
		var raw []byte
		if err = tx.QueryRowContext(ctx, `SELECT icon FROM `+table+` WHERE `+key+`=$1 AND code=$2`, id, code).Scan(&raw); err != nil {
			return err
		}
		mono, color, err := makeAwardDeviceArt(raw)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE `+table+` SET icon_mono=$3, icon_color=$4 WHERE `+key+`=$1 AND code=$2`, id, code, mono, color); err != nil {
			return err
		}
	}
	return nil
}

// Device queries are for one linked slot and one achievement. The current
// release, history baseline and earned state are enforced on the server.
func deviceAwardArt(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if !projectID.MatchString(in.Game) || !awardCode.MatchString(in.Code) ||
		(in.Operation != "mono" && in.Operation != "color") || in.Nick != "" || in.Text != "" || in.Action != "" {
		return errDenied
	}
	var linked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM profile_links WHERE device=$1 AND slot=$2 AND account_id=$3)`,
		digest(in.Device), in.Slot, uid).Scan(&linked); err != nil {
		return err
	}
	if !linked {
		return errDenied
	}
	var img []byte
	var visible bool
	err := tx.QueryRowContext(ctx, `SELECT
  NOT p.secret OR coalesce(a.progress=p.goal,false),
  CASE WHEN NOT p.secret OR coalesce(a.progress=p.goal,false)
       THEN CASE WHEN $4='mono' THEN art.icon_mono ELSE art.icon_color END END
 FROM current_achievement_presentation p
 JOIN developer_published_achievement_presentation art ON art.project=p.project AND art.code=p.code
 LEFT JOIN profile_visible_awards a ON a.account_id=$3 AND a.game=p.project AND a.code=p.code AND a.goal=p.goal
 WHERE p.project=$1 AND p.code=$2`, in.Game, in.Code, uid, in.Operation).Scan(&visible, &img)
	if errors.Is(err, sql.ErrNoRows) {
		// A retired secret must not become visible simply because its artwork is gone.
		if err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM developer_secret_achievement_codes
 WHERE project=$1 AND code=$2)`, in.Game, in.Code).Scan(&visible); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	out.Code = "hidden"
	if visible {
		out.Code = "visible"
		out.Value = hex.EncodeToString(img)
	}
	return nil
}

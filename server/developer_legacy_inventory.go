package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

type legacyBuildCursor struct {
	Game string `json:"game"`
	Hash string `json:"sha512"`
}

type legacyBuildInventoryItem struct {
	legacyBuildCursor
	Bytes     int64  `json:"bytes"`
	Status    string `json:"status"`
	hasChunks bool
}

type legacyBuildInventoryPage struct {
	Mode             string                     `json:"mode"`
	Provider         string                     `json:"provider"`
	ProviderMaxBytes int64                      `json:"provider_max_bytes"`
	HistoryMinBytes  int64                      `json:"history_min_bytes"`
	Items            []legacyBuildInventoryItem `json:"items"`
	NextCursor       string                     `json:"next_cursor,omitempty"`
}

func decodeLegacyBuildCursor(token string) (legacyBuildCursor, error) {
	var cursor legacyBuildCursor
	if token == "" {
		return cursor, nil
	}
	if len(token) > 2048 {
		return cursor, errors.New("invalid --after cursor")
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(raw, &cursor) != nil || !projectID.MatchString(cursor.Game) ||
		len(cursor.Hash) == 0 || len(cursor.Hash) > 512 || strings.ContainsRune(cursor.Hash, 0) {
		return cursor, errors.New("invalid --after cursor")
	}
	return cursor, nil
}

func legacyBuildInventoryCommand(ctx context.Context, db *sql.DB, output, usage io.Writer, args []string) error {
	flags := flag.NewFlagSet("legacy-builds-inventory", flag.ContinueOnError)
	flags.SetOutput(usage)
	limit := flags.Int("limit", 5, "number of archives to verify (1–25)")
	after := flags.String("after", "", "resume from next_cursor printed by the previous page")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *limit < 1 || *limit > 25 {
		return errors.New("legacy-builds-inventory expects --limit 1–25 and optional --after cursor; read-only")
	}
	cursor, err := decodeLegacyBuildCursor(*after)
	if err != nil {
		return err
	}
	page, err := readLegacyBuildInventory(ctx, db, cursor, *limit)
	if err != nil {
		return fmt.Errorf("legacy build inventory: %w", err)
	}
	out := json.NewEncoder(output)
	out.SetIndent("", "  ")
	return out.Encode(page)
}

func readLegacyBuildInventory(ctx context.Context, db *sql.DB, after legacyBuildCursor, limit int) (legacyBuildInventoryPage, error) {
	page := legacyBuildInventoryPage{
		Mode: "dry-run", Provider: "github-contents",
		ProviderMaxBytes: githubBuilds{}.nativeUploadMaxBytes(),
		HistoryMinBytes:  legacyBuildFloor + 1,
		Items:            make([]legacyBuildInventoryItem, 0, limit+1),
	}
	// The page and all of its chunk reads see one consistent snapshot. This
	// command never contacts the provider or reads its credentials. PostgreSQL
	// itself enforces that the transaction cannot change data.
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
 SELECT b.project,b.sha512,b.bytes,`+legacyBuildArchive+`
 FROM developer_builds b
 WHERE (b.project,b.sha512)>($1,$2)
   AND (b.bytes>$3 OR `+legacyBuildArchive+`)
 ORDER BY b.project,b.sha512 LIMIT $4`, after.Game, after.Hash, legacyBuildFloor, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item legacyBuildInventoryItem
		if err := rows.Scan(&item.Game, &item.Hash, &item.Bytes, &item.hasChunks); err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		cursor, err := json.Marshal(page.Items[limit-1].legacyBuildCursor)
		if err != nil {
			return page, err
		}
		page.NextCursor = base64.RawURLEncoding.EncodeToString(cursor)
	}
	for i := range page.Items {
		item := &page.Items[i]
		switch {
		case !buildHash.MatchString(item.Hash) || item.Bytes <= legacyBuildFloor || item.Bytes > largeBuildLimit:
			item.Status = "invalid_legacy_metadata"
		case !item.hasChunks:
			// Until a different provider is introduced, no upload could
			// produce a valid history-size row without its database chunks.
			item.Status = "missing_legacy_chunks"
		default:
			err := checkLegacyBuildChunks(ctx, tx, item.Game, item.Hash, item.Bytes, io.Discard)
			if errors.Is(err, errLargeBuildCorrupt) {
				item.Status = "corrupt_legacy_chunks"
			} else if err != nil {
				return page, err
			} else if item.Bytes > page.ProviderMaxBytes {
				item.Status = "verified_over_provider_limit"
			} else {
				item.Status = "verified_in_provider_range"
			}
		}
	}
	return page, tx.Commit()
}

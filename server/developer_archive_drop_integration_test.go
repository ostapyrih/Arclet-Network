package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lib/pq"
)

const archiveDropFile = "069_drop_empty_developer_large_build_chunks.sql"

func TestDropRetiredBuildArchiveMigration(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_STORAGE") != "1" {
		t.Skip("requires temporary loopback PostgreSQL")
	}
	state := func(t *testing.T, db *sql.DB, exists, migrated bool) {
		t.Helper()
		var table, ledger bool
		if err := db.QueryRow(`SELECT to_regclass('developer_large_build_chunks') IS NOT NULL,
 EXISTS(SELECT FROM schema_migrations WHERE name=$1)`, archiveDropFile).Scan(&table, &ledger); err != nil ||
			table != exists || ledger != migrated {
			t.Fatalf("archive exists=%t, ledger applied=%t (%v); want %t/%t", table, ledger, err, exists, migrated)
		}
	}
	t.Run("fresh_install", func(t *testing.T) {
		db := isolatedLoopbackBuildDB(t)
		state(t, db, false, true)
	})
	t.Run("locked_or_nonempty_then_empty_rollout", func(t *testing.T) {
		before := t.TempDir()
		files, err := filepath.Glob("../migrations/*.sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			name := filepath.Base(path)
			if name >= archiveDropFile {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(before, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		db, dsn := isolatedLoopbackDSNWithMigrations(t, before)
		state(t, db, true, false)
		// If another connection is reading/writing this table, NOWAIT keeps
		// deployment from silently queuing an exclusive lock behind it.
		blocker, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Rollback()
		if _, err := blocker.Exec("LOCK TABLE developer_large_build_chunks IN ACCESS SHARE MODE"); err != nil {
			t.Fatal(err)
		}
		var locked *pq.Error
		if err := migrateFrom(context.Background(), db, "../migrations"); !errors.As(err, &locked) || locked.Code != "55P03" {
			t.Fatalf("migration did not safely reject a concurrent lock: %v", err)
		}
		state(t, db, true, false)
		if err := blocker.Rollback(); err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.Exec(q, args...); err != nil {
				t.Fatal(err)
			}
		}
		digest := strings.Repeat("a", 128)
		payload := []byte{0, 5, 0, 6}
		exec("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('ArchiveFixture','','','')")
		exec(`INSERT INTO developer_projects(game,owner_id,title) SELECT 'archive-fixture',id,'Fixture' FROM accounts WHERE nick='ArchiveFixture'`)
		exec(`INSERT INTO developer_builds(project,sha512,bytes,version,architectures) VALUES('archive-fixture',$1,10,1,'ESP32-S3')`, digest)
		exec(`INSERT INTO developer_large_build_chunks(project,sha512,part,data) VALUES('archive-fixture',$1,0,$2)`, digest, payload)
		exec(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
 VALUES('archive-fixture',$1,'Fixture','','','','{}','approved')`, digest)

		if err := migrateFrom(context.Background(), db, "../migrations"); err == nil || !strings.Contains(err.Error(), "not empty") {
			t.Fatalf("migration did not refuse existing bytes: %v", err)
		}
		state(t, db, true, false)
		var got []byte
		if err := db.QueryRow(`SELECT data FROM developer_large_build_chunks WHERE project='archive-fixture'`).Scan(&got); err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("refused migration lost the test bytes: %v / %v", got, err)
		}
		// Remove test fixture bytes only. The migration itself never does.
		exec(`DELETE FROM developer_large_build_chunks WHERE project='archive-fixture'`)
		if err := migrateFrom(t.Context(), db, "../migrations"); err != nil {
			t.Fatal(err)
		}
		state(t, db, false, true)
		var status string
		if err := db.QueryRow(`SELECT status FROM developer_submissions WHERE project='archive-fixture'`).Scan(&status); err != nil || status != "approved" {
			t.Fatalf("ordinary review state lost after dropping the empty archive: %q %v", status, err)
		}
		if err := migrateFrom(t.Context(), db, "../migrations"); err != nil {
			t.Fatalf("second startup should be idempotent: %v", err)
		}
		// Stage 2's production code is byte-for-byte identical to Stage 1.
		// The same Go handlers must work on this post-drop schema, which is
		// the supported rollback target.
		// Isolate the ordinary review test's queue from the earlier fixture.
		exec(`UPDATE developer_submissions SET status='changes' WHERE project='archive-fixture'`)
		t.Setenv("ARCLET_LISTING_TEST_DSN", dsn)
		t.Run("stage1_handlers_after_drop", TestDeveloperBuildUploadCompatibility)
	})
}

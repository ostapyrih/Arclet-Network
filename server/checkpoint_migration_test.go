package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func verifyCheckpointMigration(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	before := t.TempDir()
	files, err := filepath.Glob("../migrations/*.sql")
	must(err)
	for _, f := range files {
		base := filepath.Base(f)
		if base == "057_drop_session_checkpoints.sql" {
			continue
		}
		data, err := os.ReadFile(f)
		must(err)
		must(os.WriteFile(filepath.Join(before, base), data, 0600))
	}
	must(migrateFrom(ctx, db, before))
	// Install the exact production Cloud Database/Files schema in the fixture.
	schema, err := os.ReadFile("../schema/game_cloud_data.sql")
	must(err)
	_, err = db.ExecContext(ctx, string(schema))
	must(err)
	_, err = db.ExecContext(ctx, `
  INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('CheckpointFixture','a','b','c');
  INSERT INTO developer_projects(game,owner_id,title) VALUES('garden',1,'Garden');
  INSERT INTO session_policy VALUES('garden',256,4,true,true,true,false);
  INSERT INTO session_saves VALUES('garden',1,'retired',decode(repeat('00',16384),'hex'));
  INSERT INTO cloud_saves(owner_id,game,size_bytes,checksum,device) VALUES(1,'garden',2,'checksum','test_device');
  INSERT INTO cloud_save_chunks(owner_id,game,revision,offset_bytes,value)
    SELECT owner_id,game,revision,0,decode('5859','hex') FROM cloud_saves WHERE game='garden';
  INSERT INTO matchmaking_queues(game,version,transport,seats,enabled) VALUES('garden',256,'wasm',2,true);
  INSERT INTO runtime_templates(game,name,version,seats,limit_instances,idle_seconds) VALUES('garden','pilot',256,2,2,120);
  INSERT INTO arclet_game_cloud.game_access(environment,game,enabled,files_enabled) VALUES('production','garden',true,true);
  INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version,access_rules)
    VALUES('production','garden','scores','database',1,NULL), ('production','garden','assets','files',1,'{}');
  INSERT INTO arclet_game_cloud.cd_objects(environment,game,name,kind,owner_id,key,schema_version,bytes,document,sha256)
    VALUES('production','garden','scores','database',1,'best',1,12,'{"score":42}',NULL),
          ('production','garden','assets','files',1,'fixture',1,1,NULL,decode(repeat('00',32),'hex'));
  INSERT INTO arclet_game_cloud.cd_local_blocks(revision,ordinal,payload)
    SELECT revision,0,decode('aa','hex') FROM arclet_game_cloud.cd_objects WHERE kind='files';
  CREATE VIEW session_saves_blocker AS SELECT game FROM public.session_saves;
`)
	must(err)
	if err := migrateFrom(ctx, db, "../migrations"); err == nil {
		t.Fatal("migration cascaded through an unexpected dependency")
	}
	var count int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM session_saves").Scan(&count))
	if count != 1 {
		t.Fatal("failed migration did not roll back")
	}
	_, err = db.ExecContext(ctx, "DROP VIEW session_saves_blocker")
	must(err)
	for i := 0; i < 2; i++ {
		must(migrateFrom(ctx, db, "../migrations"))
		var intact bool
		err := db.QueryRowContext(ctx, `
  SELECT to_regclass('public.session_saves') IS NULL
    AND (SELECT count(*) FROM schema_migrations WHERE name='057_drop_session_checkpoints.sql')=1
    AND EXISTS(SELECT FROM cloud_save_chunks WHERE game='garden' AND value=decode('5859','hex'))
    AND EXISTS(SELECT FROM matchmaking_queues WHERE game='garden' AND enabled AND seats=2)
    AND EXISTS(SELECT FROM runtime_templates WHERE game='garden' AND name='pilot' AND seats=2)
    AND EXISTS(SELECT FROM session_policy WHERE game='garden' AND version=256)
    AND EXISTS(SELECT FROM arclet_game_cloud.cd_objects WHERE kind='database' AND document='{"score":42}')
    AND EXISTS(SELECT FROM arclet_game_cloud.cd_local_blocks WHERE payload=decode('aa','hex'))
    AND EXISTS(SELECT FROM arclet_game_cloud.cd_collections WHERE name='scores' AND used_bytes=12 AND used_items=1)
`).Scan(&intact)
		if err != nil || !intact {
			t.Fatalf("migration %d changed an unrelated row or left the legacy table: %v", i, err)
		}
	}
}

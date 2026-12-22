package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func inspectBuiltPackageForTest(game string, blob []byte, module ...[]byte) (developerPackage, error) {
	return inspectBuiltPackage(context.Background(), game, blob, slices.Concat(module...))
}

// storeModuleFixture records a server module as a finished build does.
func storeModuleFixture(t *testing.T, db *sql.DB, game, source string, pkg developerPackage, module []byte) {
	t.Helper()
	builds, err := compileUploadServiceBuilds(game, source, pkg, module)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, b := range builds {
		if err := recordServiceBuild(t.Context(), tx, b); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// recordBuiltFixture stores one release whose single target is this exact
// package, through the same code as a finished worker result.
func recordBuiltFixture(t *testing.T, db *sql.DB, owner int64, game string, blob []byte, declarations ...draftDeclaration) (source string) {
	t.Helper()
	pkg, err := inspectBuiltPackageForTest(game, blob)
	if err != nil {
		t.Fatal(err)
	}
	source = hashHex([]byte("sources of " + hashHex(blob)))
	release := sourcePackage{Game: game, Version: pkg.version, SDK: pkg.compatibility.SDKVersion, Digest: source, Declarations: declarations}
	if declarations == nil {
		release.Declarations = []draftDeclaration{}
	}
	if err := recordRelease(t.Context(), db, owner, release, 100); err != nil {
		t.Fatal(err)
	}
	target := pkg.inspection.Targets[0].Architecture
	if _, err := db.Exec(`UPDATE developer_release_targets SET status='building' WHERE project=$1 AND version=$2 AND target=$3`, game, pkg.version, target); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM developer_release_targets WHERE project=$1 AND version=$2 AND target<>$3`, game, pkg.version, target); err != nil {
		t.Fatal(err)
	}
	job := releaseJob{Game: game, Digest: source, Target: target, Attempt: 1, version: pkg.version, sdk: release.SDK}
	if err := recordReleaseBuild(t.Context(), db, job, releaseResult{SHA512: hashHex(blob), Compiler: "fixture"}, blob, nil); err != nil {
		t.Fatal(err)
	}
	return source
}

func releaseRow(t *testing.T, db *sql.DB, game string, version int) (out struct {
	SourceDigest string `json:"source_digest"`
	Targets      []struct{ Target, Status, Error, SHA512 string }
}) {
	t.Helper()
	var raw []byte
	if err := db.QueryRow(releaseStatusSQL, game, version).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return
}

// renamedPackage gives an unsigned-content fixture another Game ID.
func renamedPackage(blob []byte, game string) []byte {
	id := blob[fxManifest+abiIDAt : fxManifest+abiIDAt+28]
	clear(id)
	copy(id, game)
	return blob
}

// canaryModule is the server module the SDK built next to the canary package.
func canaryModule(t *testing.T) []byte {
	t.Helper()
	code, err := os.ReadFile(strings.TrimSuffix(os.Getenv("ARCLET_PRIVATE_CANARY_PACKAGE"), ".arc") + ".server.wasm")
	if err != nil {
		t.Fatal(err)
	}
	return code
}

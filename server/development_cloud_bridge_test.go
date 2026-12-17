package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func bridgeCloudFixtureMount(t *testing.T, c devCredentialConfig) developmentExtraMount {
	t.Helper()
	// This fixture accepts just a single small PNG profile, not arbitrary content.
	inspect := func(_ context.Context, r io.Reader) error {
		raw, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		conf, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil || conf.Width != 1 || conf.Height != 1 {
			return errDenied
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil || img.Bounds() != image.Rect(0, 0, 1, 1) {
			return errDenied
		}
		return nil
	}
	bad := c
	a := bad.Authority.(devBridgeAuthority)
	a.client = &http.Client{}
	bad.Authority = a
	if h, e := developmentCloudHandler(t.Context(), bad, inspect); e == nil || h != nil {
		t.Fatal("unconfigured bridge accepted")
	}
	mux := http.NewServeMux()
	t.Setenv(devFilesFlag, "0")
	t.Setenv(devCloudFlag, "0")
	if err := mountDevelopmentCloudData(t.Context(), mux, c, nil); err != nil {
		t.Fatal(err)
	}
	if _, pattern := mux.Handler(httptest.NewRequest("GET", "/api/v1/cloud-data/files/images", nil)); pattern != "" {
		t.Fatal("disabled route mounted")
	}
	checkRoutes := func(db, files string) {
		t.Helper()
		var fn func(context.Context, io.Reader) error
		if files == "1" {
			fn = inspect
		}
		t.Setenv(devCloudFlag, db)
		t.Setenv(devFilesFlag, files)
		routes := http.NewServeMux()
		if err := mountDevelopmentCloudData(t.Context(), routes, c, fn); err != nil {
			t.Fatal(err)
		}
		for kind, flag := range map[string]string{"database": db, "files": files} {
			_, pattern := routes.Handler(httptest.NewRequest("GET", "/api/v1/cloud-data/"+kind+"/items", nil))
			if (pattern != "") != (flag == "1") {
				t.Fatalf("incorrect %s route for db=%s files=%s", kind, db, files)
			}
		}
	}
	checkRoutes("1", "0")
	checkRoutes("0", "1")
	t.Setenv(devCloudFlag, "1")
	if err := mountDevelopmentCloudData(t.Context(), mux, c, nil); err == nil {
		t.Fatal("missing content policy accepted")
	}
	if err := mountDevelopmentCloudData(t.Context(), mux, c, inspect); err != nil {
		t.Fatal(err)
	}
	return func(ctx context.Context, integratedMux *http.ServeMux, cfg devCredentialConfig) error {
		return mountDevelopmentCloudData(ctx, integratedMux, cfg, inspect)
	}
}

func verifyBridgeCloud(t *testing.T, srv *httptest.Server, c devCredentialConfig, lease string, actor int64, scope request) func(int) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var imageBytes bytes.Buffer
	must(png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	values := map[string][]byte{"database/inventory/slot1": []byte(`{"qty": 7}`), "files/images/thumbnail": imageBytes.Bytes()}
	call := func(path string, data []byte, want int) []byte {
		t.Helper()
		method := "GET"
		if data != nil {
			method = "PUT"
		}
		r, e := http.NewRequestWithContext(t.Context(), method, srv.URL+"/api/v1/cloud-data/"+path, bytes.NewReader(data))
		must(e)
		r.Header.Set("Authorization", "Bearer "+lease)
		if data != nil {
			r.Header.Set("Arclet-Schema", "1")
			r.Header.Set("Arclet-Revision", "0")
			r.Header.Set("Content-Type", "application/json")
			if strings.HasPrefix(path, "files/") {
				r.Header.Set("Content-Type", "application/octet-stream")
				r.Header.Set("Arclet-SHA256", fmt.Sprintf("%x", sha256.Sum256(data)))
			}
		}
		resp, e := srv.Client().Do(r)
		must(e)
		defer resp.Body.Close()
		got, e := io.ReadAll(resp.Body)
		must(e)
		if resp.StatusCode != want {
			t.Fatalf("bridge Cloud Data %s %s: got %d expected %d", method, path, resp.StatusCode, want)
		}
		return got
	}
	// Even a projected, signed, registered build requires an explicit grant.
	for path := range values {
		call(path, nil, 403)
	}
	owner := verifyCloudOwnerPlane(t, c.DB, scope, actor)
	// Only the separate PNG fixture is allowed to enable Files, never the Console.
	_, e := c.DB.Exec(`UPDATE arclet_cloud_data.dev_access SET can_files=true
 WHERE game=$1 AND version=$2 AND sha512=$3`, scope.Game, *scope.Version, scope.ServiceBuild)
	must(e)
	_, e = c.DB.Exec(`INSERT INTO arclet_cloud_data.cd_collections(environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit)
 VALUES ('development',$1,'images','files',1,1,4096,2)`, scope.Game)
	must(e)
	for path, data := range values {
		// No cross-project read from the paired fixture with the same keys.
		call(path, nil, 404)
		call(path, data, 204)
	}
	check := func(want int) {
		t.Helper()
		for path, data := range values {
			got := call(path, nil, want)
			if want == 200 && !bytes.Equal(data, got) {
				t.Fatal("bridge actor read incorrect bytes")
			}
			if want == 403 {
				call(path, data, want)
			}
		}
	}
	check(200)
	owner()
	t.Setenv(devFilesFlag, "0")
	call("database/inventory/slot1", nil, 200)
	call("files/images/thumbnail", nil, 403)
	t.Setenv(devFilesFlag, "1")
	t.Setenv(devCloudFlag, "0")
	call("database/inventory/slot1", nil, 403)
	call("files/images/thumbnail", nil, 200)
	t.Setenv(devCloudFlag, "1")
	var count int
	must(c.DB.QueryRow("SELECT count(*) FROM arclet_cloud_data.cd_objects WHERE owner_id=$1 AND environment='development'", actor).Scan(&count))
	if count != 2 {
		t.Fatal("expected exactly two Development actor objects")
	}
	tx, e := c.DB.BeginTx(t.Context(), nil)
	must(e)
	defer tx.Rollback()
	g, e := c.verifyDevCloudLaunch(t.Context(), tx, lease)
	must(e)
	if g.AccountID != actor || g.Channel != "test" || g.Environment != "development" {
		t.Fatal("bridge scope mismatch")
	}
	for _, table := range []string{"development_service_credentials", "development_bridge_subjects", "development_bridge_projects", "developer_builds", "development_modules", "session_policy", "arclet_cloud_data.dev_access"} {
		_, err := c.DB.Exec("SELECT FROM " + table + " FOR UPDATE NOWAIT")
		state, ok := err.(interface{ SQLState() string })
		if !ok || state.SQLState() != "55P03" {
			t.Fatalf("missing shared revocation lock for %s: %v", table, err)
		}
	}
	must(tx.Rollback())
	t.Log("Cloud Data bridge: signed P-256 Testers grant reached only a separate Dev actor; JSON and PNG round trips, seven local authorization locks verified")
	return check
}

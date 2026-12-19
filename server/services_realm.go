package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"time"
)

const (
	realmProduction    = "production"
	realmDevelopment   = "development"
	realmTesters       = "testers"
	scopeAvailable     = "available"
	scopeOther         = "other-deployment"
	scopeShared        = "not-separated"
	scopeRuntimeShared = "shared-read-only"
)

func validServicesRealm(s string) bool {
	return s == realmProduction || s == realmDevelopment || s == realmTesters
}
func productionServicesDeployment() bool  { return os.Getenv("ARCLET_ENV") == realmProduction }
func developmentServicesDeployment() bool { return os.Getenv("ARCLET_ENV") == realmDevelopment }
func consoleServicesDeployment() string {
	if productionServicesDeployment() {
		return "Production"
	}
	if developmentServicesDeployment() {
		return "Development"
	}
	if os.Getenv("ARCLET_ENV") == testersLabIssuerMode {
		return "Testers Lab"
	}
	return "Unspecified"
}
func scopedServicesQuery(r *http.Request) (string, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", err
	}
	params, explicit := q["environment"]
	if !explicit {
		return "", nil
	}
	if len(params) != 1 || !validServicesRealm(params[0]) {
		return "", errConflict
	}
	return params[0], nil
}

type serviceRealmScope struct {
	Matchmaking         string `json:"matchmaking"`
	Runtime             string `json:"runtime"`
	Diagnostics         string `json:"diagnostics"`
	Sessions            string `json:"sessions"`
	Achievements        string `json:"achievements"`
	AchievementProgress string `json:"achievementProgress"`
	RPCProbe            bool   `json:"rpcProbe"`
}

// The common scoped router is on the canonical deployment. Test fixtures can
// exercise its data path without changing the existing isolated lab routes.
func exactServiceLanesOnPrimary() bool {
	return productionServicesDeployment() && os.Getenv("MATCH_HOST") != ""
}

func servicesRealmScope(realm string) serviceRealmScope {
	s := serviceRealmScope{Matchmaking: scopeOther, Runtime: scopeOther, Diagnostics: scopeOther, Sessions: scopeOther,
		Achievements: scopeOther, AchievementProgress: scopeShared}
	switch {
	case realm == realmProduction && productionServicesDeployment():
		// Primary's ordinary game worker runs registered Store policy. The
		// Testers device gateway forwards to a different Development worker;
		// the primary Cloud module path bypasses this worker's telemetry.
		s.Matchmaking, s.Runtime, s.Diagnostics, s.Sessions = scopeAvailable, scopeAvailable, scopeAvailable, scopeAvailable
		s.Achievements = "store"
	case (realm == realmDevelopment || realm == realmTesters) && developmentServicesDeployment():
		// Both routes may use the same isolated pool. Private credentials,
		// templates and persisted time series have no trustworthy realm tag.
		s.Matchmaking, s.Diagnostics, s.Sessions = scopeShared, scopeShared, scopeShared
	}
	if realm == realmDevelopment && (productionServicesDeployment() || developmentServicesDeployment()) {
		s.Achievements = "drafts" // project-global authoring, no runtime progress
		s.RPCProbe = developmentServicesDeployment()
	}
	if realm == realmTesters && productionServicesDeployment() {
		s.Achievements = "test-builds" // primary owns Testers distribution/permits
	}
	if exactServiceLanesOnPrimary() && validServicesRealm(realm) {
		s.Matchmaking, s.Runtime, s.Diagnostics = scopeAvailable, scopeAvailable, scopeAvailable
	}
	return s
}

// Runtime inventory is physically isolated even though Development and Testers
// may share the same worker. Unlike diagnostics, knowing a particular server
// exists on that worker does not need a logical channel tag. The caller must
// already hold owner rights on this deployment; do not proxy device credentials.
func runtimeInventoryScope(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, realm string) (string, error) {
	if exactServiceLanesOnPrimary() && validServicesRealm(realm) {
		return scopeAvailable, nil
	}
	if realm == realmProduction && productionServicesDeployment() {
		return scopeAvailable, nil
	}
	if developmentServicesDeployment() && (realm == realmDevelopment || realm == realmTesters) {
		var isolated bool
		err := db.QueryRowContext(ctx, `SELECT current_database()='arclet_development'`).Scan(&isolated)
		if isolated {
			return scopeRuntimeShared, err
		}
		return scopeOther, err
	}
	return scopeOther, nil
}

// The predicate is generated only from internal trusted scope expressions.
// A release must have a published Store record and no local Development
// registration shadowing that version. A packed version isn't a realm.
func consoleStoreVersionSQL(game, version string) string {
	return `EXISTS(SELECT FROM developer_builds b WHERE b.project=` + game + ` AND b.version=` + version + ` AND (` + storeReleasedBuild + `))
 AND NOT EXISTS(SELECT FROM development_modules scoped_dev WHERE scoped_dev.game=` + game + ` AND scoped_dev.version=` + version + `)`
}

type scopedTestBuild struct {
	Version      int             `json:"version"`
	Digest       string          `json:"build_sha512"`
	Declarations json.RawMessage `json:"declarations"`
	Policy       int64           `json:"-"`
}

type scopedQueueCatalog func(context.Context, *sql.Tx, string, int64, string) (json.RawMessage, error)

func loadScopedServices(ctx context.Context, tx *sql.Tx, g *gameUsage, month string, uid int64) error {
	return loadScopedServicesWithQueues(ctx, tx, g, month, uid, func(ctx context.Context, tx *sql.Tx, game string, owner int64, realm string) (json.RawMessage, error) {
		var rows json.RawMessage
		err := tx.QueryRowContext(ctx, serviceLaneQueueRowsSQL, game, owner, realm).Scan(&rows)
		return rows, err
	})
}

func loadScopedServicesWithQueues(ctx context.Context, tx *sql.Tx, g *gameUsage, month string, uid int64, exactQueues scopedQueueCatalog) error {
	exact := exactQueues != nil && exactServiceLanesOnPrimary()

	s := gameServices{Queues: json.RawMessage("[]"), Versions: json.RawMessage("[]"), Releases: json.RawMessage("[]"),
		Collections: json.RawMessage("[]"), UsageMonth: month, SnapshotAt: time.Now().UTC()}
	sf := servicesRealmScope(g.Realm)
	runtimeScope, err := runtimeInventoryScope(ctx, tx, g.Realm)
	if err != nil {
		return err
	}
	sf.Runtime = runtimeScope
	s.Scope = &sf
	g.Services = &s
	if g.Realm == realmTesters && sf.Achievements == "test-builds" {
		rows, err := tx.QueryContext(ctx, `SELECT b.version,b.sha512,coalesce(d.declarations,'null'::jsonb),b.policy
 FROM developer_builds b JOIN developer_projects p ON p.game=b.project
 LEFT JOIN developer_build_achievement_declarations d USING(project,sha512)
 WHERE b.project=$1 AND p.owner_id=$2 AND (`+testPermitLive+`)
 AND (b.test_shared OR EXISTS(SELECT FROM commands c WHERE c.game=b.project AND c.build_hash=b.sha512 AND
 c.operation='test' AND c.state IN ('queued','running') AND c.expires>statement_timestamp()))
 ORDER BY b.created_at DESC,b.sha512 LIMIT 32`, g.Game, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		testBuilds := make([]scopedTestBuild, 0)
		s.TestAchievementBuilds = &testBuilds
		// Runtime readiness is unknown on primary; keep verified build
		// declarations distinct from nonexistent/live queue facts.
		releases := make([]map[string]any, 0)
		for rows.Next() {
			var b scopedTestBuild
			if err = rows.Scan(&b.Version, &b.Digest, &b.Declarations, &b.Policy); err != nil {
				return err
			}
			testBuilds = append(testBuilds, b)
			if b.Policy == 0 {
				continue
			}
			releases = append(releases, map[string]any{"version": b.Version, "build_sha512": b.Digest, "stage": realmTesters,
				"wasm": b.Policy&4 != 0, "relay": b.Policy&2 != 0, "player_create": b.Policy&1 != 0, "capacity": (b.Policy >> 8) & 255,
				"kind": "sessions", "registered": false, "wasm_registered": false, "queue_eligible": false, "published": false,
				"rpc": nil})
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if !exact {
			s.Releases, err = json.Marshal(releases)
			return err
		}
	}
	if exact {
		if err = tx.QueryRowContext(ctx, serviceLaneReleaseRowsSQL, g.Game, uid, g.Realm).Scan(&s.Releases); err != nil {
			return err
		}
		s.Queues, err = exactQueues(ctx, tx, g.Game, uid, g.Realm)
		if err != nil || g.Realm != realmProduction {
			return err
		}
		return loadLegacySharedCollections(ctx, tx, g.Game, &s)
	}
	if sf.Matchmaking != scopeAvailable && !sf.RPCProbe {
		return nil
	}

	var raw []byte
	if err := tx.QueryRowContext(ctx, serviceReleasesSQL, g.Game, sf.RPCProbe, uid).Scan(&raw); err != nil {
		return err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return err
	}
	filtered := make([]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		var d struct {
			Version   int    `json:"version"`
			Stage     string `json:"stage"`
			Published bool   `json:"published"`
		}
		if err := json.Unmarshal(row, &d); err != nil {
			return err
		}
		if sf.RPCProbe && d.Stage == realmDevelopment || sf.Matchmaking == scopeAvailable && d.Stage == realmProduction && d.Published {
			filtered = append(filtered, row)
			if g.storeVersions == nil {
				g.storeVersions = make(map[int]bool)
			}
			g.storeVersions[d.Version] = true
		}
	}
	if s.Releases, err = json.Marshal(filtered); err != nil {
		return err
	}
	if sf.Matchmaking == scopeAvailable {
		if err = tx.QueryRowContext(ctx, scopedQueueRowsSQL, g.Game, uid).Scan(&s.Queues); err != nil {
			return err
		}
		return loadLegacySharedCollections(ctx, tx, g.Game, &s)
	}
	return nil
}

func loadLegacySharedCollections(ctx context.Context, tx *sql.Tx, game string, s *gameServices) error {
	return tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(c),'[]'::json) FROM (
 SELECT 'shared' AS kind,'' AS collection,count(*) AS records,sum(octet_length(value)) AS bytes
 FROM shared_rpc WHERE game=$1 HAVING count(*)>0) c`, game).Scan(&s.Collections)
}

// Actual runtime or queue selection must verify the exact Store build before
// allowing any scoped operation. Existing unscoped clients use the old path.
func consoleStoreBuild(ctx context.Context, db *sql.DB, game string, version int) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT `+consoleStoreVersionSQL("$1", "$2"), game, version).Scan(&ok)
	return ok, err
}

func scopedProjectOwner(ctx context.Context, db *sql.DB, game string, uid int64) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT owner_id=$2 FROM developer_projects WHERE game=$1`, game, uid).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

func migrate(ctx context.Context, db *sql.DB) error {
	return migrateFrom(ctx, db, "/migrations")
}

func migrateFrom(ctx context.Context, db *sql.DB, dir string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(714002)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations(name text PRIMARY KEY, digest text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil || len(files) == 0 {
		return fmt.Errorf("missing migrations")
	}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		name := filepath.Base(file)
		digest := fmt.Sprintf("%x", sha256.Sum256(body))
		var old string
		err = tx.QueryRowContext(ctx, "SELECT digest FROM schema_migrations WHERE name=$1", name).Scan(&old)
		if err == nil {
			if old != digest {
				return fmt.Errorf("migration changed: %s", name)
			}
			continue
		}
		if err != sql.ErrNoRows {
			return err
		}
		if _, err = tx.ExecContext(ctx, string(body)); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(name,digest) VALUES($1,$2)", name, digest); err != nil {
			return err
		}
		log.Print("applied ", name)
	}
	return tx.Commit()
}

func routes(ready func(context.Context) bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if !ready(ctx) {
			w.WriteHeader(503)
			io.WriteString(w, `{"protocol":1,"ready":false}`)
			return
		}
		io.WriteString(w, `{"protocol":1,"ready":true}`)
	})
	return mux
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "check" {
		c := http.Client{Timeout: 2 * time.Second}
		r, err := c.Get("http://127.0.0.1:8080/api/v1/status")
		if err != nil || r.StatusCode != 200 {
			os.Exit(1)
		}
		r.Body.Close()
		return
	}
	if len(os.Args) > 2 && len(os.Args) < 5 && os.Args[1] == "node" {
		if err := runNode(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	db, err := sql.Open("postgres", "connect_timeout=2")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(3)
	if len(os.Args) == 3 && os.Args[1] == "admin" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err = grantAdmin(ctx, db, os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 {
		if os.Args[1] != "migrate" {
			log.Fatal("unknown command")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err = migrate(ctx, db); err != nil {
			log.Fatal(err)
		}
		return
	}
	if website, err = parseWebOrigins(os.Getenv("ARCLET_API_HOST"), os.Getenv("ARCLET_WEB_ORIGINS")); err != nil {
		log.Fatal(err)
	}
	if storeMirror, err = openStoreMirror(os.Getenv("ARCLET_STORE_DIR")); err != nil {
		log.Fatal(err)
	}
	matches, err := beginHub(db, 8788)
	if err != nil {
		log.Fatal(err)
	}
	nodesCtx, cancelNodes := context.WithTimeout(context.Background(), 5*time.Second)
	err = matches.loadNodes(nodesCtx)
	cancelNodes()
	if err != nil {
		log.Fatal("match servers: ", err)
	}
	go matches.watchNodes()
	runtimeCtx, cancelRuntime := context.WithTimeout(context.Background(), 2*time.Second)
	if !matches.startRuntimeManager(runtimeCtx) {
		log.Print("Runtime worker not available; Sessions are unaffected")
	}
	cancelRuntime()
	if allowPublicStoreWatch(os.Getenv("ARCLET_ENV")) {
		if storeMirror.dir != "" {
			go watchStoreMirror(storeMirror)
		}
		go watchStore(db)
		go reconcileDeveloperReleases(db)
	}
	devTLS, err := startDevelopmentTLS(db, matches, bindDevelopmentCloudData)
	if err != nil {
		log.Fatal(err)
	}
	if devTLS != nil {
		defer devTLS.Close()
	}
	bridgeIssuer, err := startTestersBridgeIssuer(db)
	if err != nil {
		log.Fatal(err)
	}
	for _, listener := range bridgeIssuer {
		defer listener.Close()
	}
	go expirePackages(db)
	handler := http.NewServeMux()
	multiplayerGateway, gatewayErr := configuredDevicePrivateMultiplayer()
	if gatewayErr != nil {
		log.Print("private multiplayer device route left unmounted: ", gatewayErr)
	} else if multiplayerGateway != nil {
		handler.Handle("POST "+devicePrivateMultiplayerPath, multiplayerGateway)
	}
	var cloudRPC func(context.Context, request) (result, error)
	if err := mountConfiguredGameCloud(db, handler, func(cfg gameCloudConfig) {
		cloudRPC = cfg.serverCall
		matches.cloud.Store(&cfg)
	}); err != nil {
		log.Print("Cloud Data game routes left unmounted: ", err)
	}
	canaryCtx, cancelCanary := context.WithTimeout(context.Background(), 2*time.Second)
	canary, canaryErr := configuredProductionDatabaseCanary(canaryCtx, db)
	cancelCanary()
	if canaryErr != nil {
		log.Print("Production Database canary left unmounted: ", canaryErr)
	} else if canary != nil {
		handler.Handle("GET "+productionDatabaseCanaryPath, canary)
		handler.Handle("PUT "+productionDatabaseCanaryPath, canary)
	}
	if exactServiceLanesOnPrimary() {
		handler.HandleFunc("POST /api/v1/developer/runtime/{game}/profile", matches.runtimeProfile)
		handler.Handle("POST "+gameServicesPath,
			gameServicesHTTP(db, serviceTestSigner(), matches.gameServicesDispatch(os.Getenv("MATCH_HOST"), 8788,
				matches.scopedQueueRequest, matches.scopedInstanceRequest)))
	}
	buildStorage := privateBuildStore()
	handler.Handle("POST /api/v1/id/{op}", identityWithBuildStorage(db, matches, dispatchStore, buildStorage, cloudRPC))
	handler.HandleFunc("GET /api/v1/id/java-cover", javaCoverHTTP(db))
	handler.Handle("GET "+signedCatalogRoute+"{document...}", signedCatalogHTTP(configuredSignedCatalogReader()))
	buildSlots := make(chan struct{}, 1)
	releases := developerReleases(db, buildSlots, buildStorage, releaseWorker(db, buildStorage))
	assets := developerAssets(db, make(chan struct{}, 6))
	handler.Handle("POST /api/v1/developer/services/{game}", serviceSettings(db))
	handler.Handle("POST /api/v1/developer/matchmaking/{game}", queueSettings(db))
	handler.Handle("GET /api/v1/developer/matchmaking/{game}/analytics", queueAnalyticsHTTP(db))
	handler.HandleFunc("POST /api/v1/developer/runtime/{game}", matches.runtimeAdmin)
	handler.HandleFunc("POST /api/v1/node/join", matches.joinNode)
	handler.HandleFunc("GET /api/v1/node/link", matches.nodeLinkHTTP)
	achievementEditor := achievementDrafts(db)
	handler.HandleFunc("GET /api/v1/developer/achievement-drafts/{game}", achievementEditor)
	handler.HandleFunc("POST /api/v1/developer/achievement-drafts/{game}", achievementEditor)
	handler.HandleFunc("GET /api/v1/developer/achievement-drafts/{game}/{code}/icon", achievementEditor)
	achievementPublisher := achievementPublication(db, readAchievementCatalog)
	handler.HandleFunc("GET /api/v1/developer/achievement-publication/{game}", achievementPublisher)
	handler.HandleFunc("POST /api/v1/developer/achievement-publication/{game}", achievementPublisher)
	handler.HandleFunc("GET /api/v1/developer/achievement-publication/{game}/{code}/icon", achievementPublisher)
	playerAchievements := playerAchievementPresentation(db)
	handler.HandleFunc("GET /api/v1/id/game-achievements/{game}", playerAchievements)
	handler.HandleFunc("GET /api/v1/id/game-achievements/{game}/{code}/icon", playerAchievements)
	projects := developerProjects(db)
	handler.Handle("GET /api/v1/developer/projects", projects)
	handler.Handle("POST /api/v1/developer/projects", projects)
	handler.Handle("GET /api/v1/developer/projects/{game}", projects)
	handler.Handle("POST /api/v1/developer/releases/{game}", releases)
	handler.Handle("GET /api/v1/developer/releases/{game}/{version}", releases)
	handler.Handle("POST /api/v1/developer/releases/{game}/{version}/rebuild", releases)
	handler.Handle("POST /api/v1/developer/releases/{game}/{version}/submit", developerReleaseSubmit(db))
	handler.Handle("GET /api/v1/developer/builds/{game}/{hash}", developerBuildDownload(db, buildSlots, buildStorage))
	handler.Handle("POST /api/v1/developer/assets/{game}/{key}", assets)
	handler.Handle("GET /api/v1/developer/assets/{game}/{key}", assets)
	handler.Handle("POST /api/v1/developer/cli/{action}", developerCLI(db))
	players := testPlayers(db)
	handler.Handle("POST /api/v1/developer/test-players/{number}", players)
	handler.Handle("DELETE /api/v1/developer/test-players/{number}", players)
	handler.HandleFunc("GET /developer/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "/web/index.html") })
	handler.HandleFunc("GET /admin/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "/web/index.html") })
	handler.HandleFunc("GET /id/account/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "/web/index.html")
	})
	handler.HandleFunc("GET /profile/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "/web/index.html")
	})
	handler.HandleFunc("GET /social/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "/web/index.html")
	})
	publicPages(handler, "/web")
	handler.Handle("GET /id/", http.StripPrefix("/id/", http.FileServer(http.Dir("/web"))))
	handler.Handle("/", routes(func(ctx context.Context) bool {
		var enabled bool
		return db.QueryRowContext(ctx, "SELECT enabled FROM network_protocol WHERE version=1").Scan(&enabled) == nil && enabled
	}))
	// Pages on the website's subdomains call the API on its main host.
	pageSources := "'self' https://ostapyrih.github.io"
	if website.api != "" {
		pageSources += " https://" + website.api
	}
	policy := "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; connect-src " + pageSources + "; img-src " + pageSources + "; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	secured := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	})

	srv := http.Server{Addr: ":8080", Handler: website.allow(website.sections(secured)), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 90 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	quit, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-quit.Done(); srv.Close() }()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
	matches.shutdown()
}

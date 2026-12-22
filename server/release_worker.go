package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// Builds run in Arclet-Builds' isolated workflow (build.yml), never here. This
// side asks for one target at a time, then reads the result and re-inspects the
// exact bytes: nothing the worker claims is trusted on its own.
type releaseJob struct {
	Game    string `json:"game"`
	Digest  string `json:"digest"`
	Target  string `json:"target"`
	Attempt int    `json:"attempt"`
	version int
	sdk     string
	expired bool
}

type releaseResult struct {
	Schema   int    `json:"schema"`
	Digest   string `json:"digest"`
	Target   string `json:"target"`
	SHA512   string `json:"sha512"`
	Bytes    int64  `json:"bytes"`
	Compiler string `json:"compiler"`
	Error    string `json:"error"`
	Server   *struct {
		SHA512 string `json:"sha512"`
		Bytes  int64  `json:"bytes"`
	} `json:"server"`
}

func (j releaseJob) resultPath() string {
	return fmt.Sprintf("/contents/results/%s/%s/%d-%s.json", j.Game, j.Digest, j.Attempt, j.Target)
}

func (g githubBuilds) dispatchBuild(ctx context.Context, job releaseJob) error {
	body, err := json.Marshal(map[string]any{"event_type": "build", "client_payload": job})
	if err != nil {
		return err
	}
	resp, err := g.request(ctx, http.MethodPost, "/dispatches", "application/vnd.github+json", bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("build dispatch: HTTP %d", resp.StatusCode)
	}
	return nil
}

func releaseJobs(ctx context.Context, db *sql.DB, status string) ([]releaseJob, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.project,r.source_digest,t.target,t.attempt,t.version,r.sdk,
	 t.changed_at<now()-make_interval(secs=>$2) FROM developer_release_targets t JOIN developer_releases r USING(project,version)
	 WHERE t.status=$1 ORDER BY t.changed_at,t.project,t.target LIMIT 16`, status, releaseBuildTimeout.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []releaseJob
	for rows.Next() {
		var j releaseJob
		if err := rows.Scan(&j.Game, &j.Digest, &j.Target, &j.Attempt, &j.version, &j.sdk, &j.expired); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// move changes one target only from the exact state this pass observed.
func (j releaseJob) move(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, from, to, reason, compiler string, hash any) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE developer_release_targets SET status=$6,error=$7,compiler=$8,sha512=$9,changed_at=now()
	 WHERE project=$1 AND version=$2 AND target=$3 AND attempt=$4 AND status=$5`,
		j.Game, j.version, j.Target, j.Attempt, from, to, reason, compiler, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (j releaseJob) fail(ctx context.Context, db *sql.DB, reason string) error {
	reason = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(reason, "\x00", ""), ""))
	if reason == "" {
		reason = "The build failed."
	}
	if len(reason) > 8000 {
		reason = strings.ToValidUTF8(reason[:8000], "")
	}
	_, err := j.move(ctx, db, "building", "failed", reason, "", nil)
	return err
}

func advanceReleaseBuilds(ctx context.Context, db *sql.DB, store githubBuilds) error {
	queued, err := releaseJobs(ctx, db, "queued")
	if err != nil {
		return err
	}
	for _, job := range queued {
		if ok, err := job.move(ctx, db, "queued", "building", "", "", nil); err != nil {
			return err
		} else if !ok {
			continue
		}
		if err := store.dispatchBuild(ctx, job); err != nil {
			// A duplicate run is harmless: equal sources write equal results.
			if _, e := job.move(ctx, db, "building", "queued", "", "", nil); e != nil {
				return e
			}
			return err
		}
	}
	building, err := releaseJobs(ctx, db, "building")
	if err != nil {
		return err
	}
	var last error
	for _, job := range building {
		if err := collectReleaseBuild(ctx, db, store, job); err != nil {
			last = fmt.Errorf("%s %s %s: %w", job.Game, versionText(job.version), job.Target, err)
		}
	}
	return last
}

func collectReleaseBuild(ctx context.Context, db *sql.DB, store githubBuilds, job releaseJob) error {
	raw, err := store.fetch(ctx, job.resultPath(), 64<<10)
	if errors.Is(err, errBuildObjectMissing) {
		if job.expired {
			return job.fail(ctx, db, "The build service did not answer. Start the build again.")
		}
		return nil
	}
	if err != nil {
		return err
	}
	var result releaseResult
	if json.Unmarshal(raw, &result) != nil || result.Schema != 1 || result.Digest != job.Digest || result.Target != job.Target {
		return job.fail(ctx, db, "The build service returned an invalid result.")
	}
	if result.Error != "" {
		return job.fail(ctx, db, result.Error)
	}
	if !buildHash.MatchString(result.SHA512) || result.Bytes < 1 || result.Bytes > githubFileLimit || len(result.Compiler) > 200 {
		return job.fail(ctx, db, "The build service returned an invalid result.")
	}
	blob, err := store.fetchBuild(ctx, job.Game, result.SHA512, result.Bytes)
	if err != nil {
		if errors.Is(err, errBuildObjectMissing) || errors.Is(err, errBuildBytes) {
			return job.fail(ctx, db, "The built package does not match its result.")
		}
		return err
	}
	var module []byte
	if s := result.Server; s != nil {
		if !buildHash.MatchString(s.SHA512) || s.Bytes < 8 || s.Bytes > serviceModuleBytes {
			return job.fail(ctx, db, "The build service returned an invalid server module.")
		}
		module, err = store.fetchObject(ctx, "servers/"+job.Game+"/"+s.SHA512+".wasm", s.SHA512, s.Bytes)
		if errors.Is(err, errBuildObjectMissing) || errors.Is(err, errBuildBytes) {
			return job.fail(ctx, db, "The server module does not match its result.")
		}
		if err != nil {
			return err
		}
	}
	err = recordReleaseBuild(ctx, db, job, result, blob, module)
	var rejected buildCompatibilityError
	if errors.As(err, &rejected) || errors.Is(err, errConflict) || errors.Is(err, invalidModule) {
		return job.fail(ctx, db, "The built package was rejected: "+err.Error())
	}
	return err
}

func recordReleaseBuild(ctx context.Context, db *sql.DB, job releaseJob, result releaseResult, blob, module []byte) error {
	pkg, err := inspectBuiltPackage(ctx, job.Game, blob, module)
	if err != nil {
		return err
	}
	if pkg.version != job.version || pkg.compatibility.SDKVersion != job.sdk ||
		len(pkg.inspection.Targets) != 1 || pkg.inspection.Targets[0].Architecture != job.Target {
		return buildCompatibilityError("Its version, SDK or architecture differs from the release.")
	}
	// Both targets register one service build; a differing server module conflicts.
	services, err := compileUploadServiceBuilds(job.Game, job.Digest, pkg, module)
	if err != nil {
		return err
	}
	compatibility, err := json.Marshal(pkg.compatibility)
	if err != nil {
		return err
	}
	inspection, err := json.Marshal(pkg.inspection)
	if err != nil {
		return err
	}
	seed, err := testSigningSeed()
	if err != nil {
		return err
	}
	permit, issued, expires, err := issueTestPermit(seed, job.Game, result.SHA512, time.Now())
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	inserted, err := tx.ExecContext(ctx, `INSERT INTO developer_builds
	 (project,sha512,version,bytes,architectures,policy,compatibility,package_inspection,test_permit,test_signed_at,test_expires_at,source_digest,target,test_shared)
	 VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9,$10,$11,$12,$13,
	  EXISTS(SELECT FROM developer_builds WHERE project=$1 AND source_digest=$12 AND test_shared)) ON CONFLICT DO NOTHING`,
		job.Game, result.SHA512, pkg.version, len(blob), pkg.arches, pkg.policy, string(compatibility), string(inspection),
		permit, issued, expires, job.Digest, job.Target)
	if err != nil {
		return err
	}
	if n, err := inserted.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return errConflict
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO developer_build_achievement_declarations
	 SELECT project,$3,declarations FROM developer_releases WHERE project=$1 AND version=$2`, job.Game, job.version, result.SHA512); err != nil {
		return err
	}
	for _, build := range services {
		if err := recordServiceBuild(ctx, tx, build); err != nil {
			return err
		}
	}
	if ok, err := job.move(ctx, tx, "building", "built", "", result.Compiler, result.SHA512); err != nil || !ok {
		return err
	}
	return tx.Commit()
}

// releaseWorker returns a wake function and keeps going until the process ends.
func releaseWorker(db *sql.DB, store githubBuilds) func() {
	if !store.buildStorageReady() {
		return func() {}
	}
	kick := make(chan struct{}, 1)
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			if err := advanceReleaseBuilds(ctx, db, store); err != nil {
				log.Print("release builds: ", err)
			}
			cancel()
			select {
			case <-ticker.C:
			case <-kick:
			}
		}
	}()
	return func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
}

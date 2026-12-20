package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

var (
	errArchiveStoreUnavailable = errors.New("large Store publishing is not enabled")
	errArchiveStoreInvalid     = errors.New("archive is not an eligible streamed native Store build")
	errArchiveStoreOversize    = errors.New("final signed Store package would exceed 128 MiB")
)

// Private archives may continue to be uploaded/downloaded independently.
// Production publication requires both signed reconciliation and the immutable
// reusable workload mode; the earlier direct pin is not a production dispatch mode.
func storeLargePublishingReady() bool {
	if os.Getenv("ARCLET_STORE_LARGE_PUBLISH") != "1" ||
		os.Getenv("ARCLET_STORE_SOURCE_FETCH") != "1" || !storeNativeV2ReconcileEnabled() ||
		os.Getenv("ARCLET_STORE_SOURCE_WORKFLOW_SHA") != "" || !storePublishingConfigured() {
		return false
	}
	if realm := os.Getenv("ARCLET_ENV"); realm != "" && realm != "production" {
		return false
	}
	_, validID := parseStoreSourceID(os.Getenv("ARCLET_STORE_SOURCE_REPOSITORY_ID"))
	return validID && validStoreWorkflowSHA(os.Getenv("ARCLET_STORE_SOURCE_REUSABLE_SHA"))
}

type archiveReviewSizes struct{ source, final int64 }

func (s archiveReviewSizes) parameters() (any, any) {
	if s.source == 0 {
		return nil, nil
	}
	return s.source, s.final
}

func (s archiveReviewSizes) equals(source, final sql.NullInt64) bool {
	if s.source == 0 {
		return !source.Valid && !final.Valid
	}
	return source.Valid && final.Valid && source.Int64 == s.source && final.Int64 == s.final
}

// Only the inspected immutable bytes count. The Store's certified package
// format is 128 bytes of certificate + 72 bytes of signature, replacing (not
// adding to) the old trailer. Short signatures cost another 128 bytes.
func predictArchiveFinalBytes(source int64, signature string) (int64, error) {
	if source <= githubFileLimit || source > largeBuildLimit {
		return 0, errArchiveStoreInvalid
	}
	final := source
	switch signature {
	case "embedded_key_verified": // 200 bytes is replaced by another 200 bytes
	case "envelope_only":
		final += 128 // replace the 72-byte signature
	default:
		return 0, errArchiveStoreInvalid
	}
	if final > largeBuildLimit {
		return 0, errArchiveStoreOversize
	}
	return final, nil
}

// The caller already authenticated and locked the project owner (submission)
// or verified an authorized reviewer and found the immutable review bindings
// (approval). No size, digest or manifest is supplied by the browser here.
func archiveReviewBuild(ctx context.Context, tx *sql.Tx, game, hash string) (archiveReviewSizes, error) {
	var source int64
	var version int
	var policy uint32
	var rawCompatibility, rawInspection []byte
	err := tx.QueryRowContext(ctx, `SELECT bytes,version,policy,compatibility,package_inspection FROM developer_builds
 WHERE project=$1 AND sha512=$2`, game, hash).Scan(&source, &version, &policy, &rawCompatibility, &rawInspection)
	if err != nil {
		return archiveReviewSizes{}, err
	}
	if source <= githubFileLimit {
		return archiveReviewSizes{}, nil
	}
	if !storeLargePublishingReady() {
		return archiveReviewSizes{}, errArchiveStoreUnavailable
	}
	var report packageInspection
	var compat buildCompatibility
	if json.Unmarshal(rawInspection, &report) != nil || report.Schema != 1 ||
		report.Format != "ACL0" || report.FormatVersion != abiPackageFormat || report.NativeABI != "1.0" ||
		report.APIMode != "native" || report.WASM != nil || report.Sessions != nil || policy != 0 ||
		!allowedLargeBuild(developerPackage{inspection: &report}, source) ||
		json.Unmarshal(rawCompatibility, &compat) != nil || !acceptedGameSDK(compat.SDKVersion) {
		return archiveReviewSizes{}, errArchiveStoreInvalid
	}
	meta, err := hex.DecodeString(compat.Manifest)
	if err != nil || len(meta) != abiManifestBytes || string(meta[:4]) != "ARCM" ||
		le.Uint16(meta[4:]) != abiPackageFormat || le.Uint16(meta[6:]) != abiManifestBytes ||
		le.Uint32(meta[12:]) != 0 || le.Uint32(meta[8:]) != uint32(version) || version <= 0 ||
		string(bytes.TrimRight(meta[abiIDAt:abiIDAt+28], "\x00")) != game ||
		!buildHash.MatchString(hash) || !projectID.MatchString(game) {
		return archiveReviewSizes{}, errArchiveStoreInvalid
	}
	final, err := predictArchiveFinalBytes(source, report.Signature)
	if err != nil {
		return archiveReviewSizes{}, err
	}

	// Validate the full ordered chunk inventory via metadata. The workload
	// endpoint hashes every byte before serving them to the publisher, so
	// storage corruption cannot be signed even if every chunk length matches.
	var count, maxPart, total int64
	var allLengths bool
	err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(max(part),-1),coalesce(sum(octet_length(data)),0),
 COALESCE(bool_and(part::bigint*$3::bigint < $4 AND octet_length(data)=least($3::bigint,$4-part::bigint*$3)),false)
 FROM developer_large_build_chunks WHERE project=$1 AND sha512=$2`, game, hash, largeBuildChunk, source).
		Scan(&count, &maxPart, &total, &allLengths)
	if err != nil {
		return archiveReviewSizes{}, err
	}
	needParts := (source + largeBuildChunk - 1) / largeBuildChunk
	if count != needParts || maxPart != needParts-1 || total != source || !allLengths {
		return archiveReviewSizes{}, errArchiveStoreInvalid
	}
	return archiveReviewSizes{source, final}, nil
}

// In addition to immutable checks in archiveReviewBuild, approve only the
// exact source whose sizing was frozen when it was submitted for review.
func archiveReviewForApproval(ctx context.Context, tx *sql.Tx, review int64) (archiveReviewSizes, error) {
	var game, hash string
	var source, final sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT project,sha512,archive_source_bytes,archive_final_bytes FROM developer_submissions
 WHERE id=$1 AND NOT listing_only AND status IN ('review','approved') FOR UPDATE`, review).
		Scan(&game, &hash, &source, &final)
	if err != nil {
		return archiveReviewSizes{}, err
	}
	if strings.TrimSpace(hash) != hash {
		return archiveReviewSizes{}, errArchiveStoreInvalid
	}
	got, err := archiveReviewBuild(ctx, tx, game, hash)
	if err != nil {
		return archiveReviewSizes{}, err
	}
	if !got.equals(source, final) {
		return archiveReviewSizes{}, errArchiveStoreInvalid
	}
	return got, nil
}

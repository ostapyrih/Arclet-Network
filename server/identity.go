package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const cookieName = "__Host-arclet"
const rounds = 600000

var nickRE = regexp.MustCompile("^[a-zA-Z0-9_]{3,20}$")
var keyRE = regexp.MustCompile("^[a-f0-9]{64}$")
var errDenied = errors.New("invalid credentials")
var errConflict = errors.New("profile conflict")

// linkConflict says why an account cannot sign in on this player of a console,
// so that the console can offer the right player instead: "account" = the player
// is linked to another account, "slot:N" = the account is linked to player N.
type linkConflict string

func (e linkConflict) Error() string { return "player link conflict" }

type request struct {
	CatalogRevision                            string `json:"catalog_revision,omitempty"`
	Environment                                string `json:"environment,omitempty"` // optional Developer Console view, never an auth realm
	ServiceBuild                               string `json:"buildSHA512,omitempty"`
	serviceOp                                  string
	sourceUploadLimit                          int64
	Play                                       *playReport
	Period                                     int
	Limit                                      int
	Public, Late                               bool
	verifiedInvite                             bool
	Version                                    *int
	Award                                      *award
	Pull, PrivateTests                         bool
	Action, Text                               string
	TitleEN, DescriptionEN                     string
	Cursor                                     int64
	java, testLease                            bool
	payload                                    []byte
	Console, Job, Free                         int64
	Storage                                    *companionStorage
	StorageTarget                              *string `json:"storage_target"`
	placement                                  bool
	Game, Operation, Firmware, Outcome, Detail string
	Games                                      map[string]int64
	Titles                                     map[string]string
	Nick                                       string
	Password                                   string
	Email                                      string
	Recovery                                   string
	Device                                     string
	Slot                                       int
	Ticket                                     string
	Code                                       string
	Token                                      string

	FactoryMAC string `json:"factoryMac"`
	Board      string `json:"board"`
	Target     string `json:"target"` // the binaries this console runs
	DevMode    bool   `json:"devMode"`

	javaIcon, javaCover []byte
	javaIcons           bool

	GameStorage     *gameStorageSync `json:"gameStorage"`
	StorageRevision *int64           `json:"storage_revision"`
	gamePrefs       bool
}
type result struct {
	storeDispatchAt time.Time

	launch         *serviceLaunch
	node           *matchNode      // that runs the match of Ticket
	changedNode    *int64          // whose settings an administrator changed
	Instance       *playerInstance `json:"instance,omitempty"`
	instanceOwner  bool
	privateMatch   bool
	Queue          *queueReply `json:"queue,omitempty"`
	ServiceBuild   string      `json:"buildSHA512,omitempty"`
	private        bool
	Environment    string `json:"environment,omitempty"`
	Value          string `json:"value,omitempty"`
	cost           consumption
	config         *sessionConfig
	Developer      json.RawMessage `json:"developer,omitempty"`
	Role           string          `json:"role,omitempty"`
	Admin          json.RawMessage `json:"admin,omitempty"`
	PlayScope      string          `json:"playScope,omitempty"`
	PlayAck        string          `json:"playAck,omitempty"`
	Usage          []gameUsage     `json:"usage,omitempty"`
	StoreAnalytics []storeMetrics  `json:"storeAnalytics,omitempty"`
	Overview       json.RawMessage `json:"overview,omitempty"`
	Capacity       int             `json:"capacity,omitempty"`
	CanCreate      bool            `json:"canCreate,omitempty"`
	player         int64
	session        []byte
	Lobby          *lobbyView   `json:"lobby,omitempty"`
	Award          *award       `json:"award,omitempty"`
	Items          []socialItem `json:"items,omitempty"`
	Next           int64        `json:"next,omitempty"`
	Unread         int          `json:"unread,omitempty"`
	payload        []byte
	Devices        json.RawMessage `json:"devices,omitempty"`
	Command        json.RawMessage `json:"command,omitempty"`
	Nick           string          `json:"nick,omitempty"`
	Avatar         string          `json:"avatar,omitempty"`
	Recovery       string          `json:"recovery,omitempty"`
	Token          string          `json:"token,omitempty"`
	Code           string          `json:"code,omitempty"`
	Ticket         string          `json:"ticket,omitempty"`
	MatchHost      string          `json:"matchHost,omitempty"`
	MatchPort      int             `json:"matchPort,omitempty"`
	Owner          bool            `json:"owner"`
	Error          string          `json:"error,omitempty"`

	NeedsFactorySerial   bool            `json:"needsFactorySerial,omitempty"`
	Recent               json.RawMessage `json:"recent,omitempty"`
	HasOlderAchievements bool            `json:"has_older_achievements,omitempty"`

	GameStorage      *gameStorageView `json:"gameStorage,omitempty"`
	GameStorageReset bool             `json:"gameStorageReset,omitempty"`
}

func digest(value string) []byte {
	hash := sha256.Sum256([]byte(value))
	return hash[:]
}
func secret(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
func derive(password string, salt []byte) []byte {
	b, err := pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	if err != nil {
		panic(err)
	}
	return b
}
func equal(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

func authenticate(ctx context.Context, tx *sql.Tx, op string, in request, out *result) (int64, error) {
	var uid int64
	if !nickRE.MatchString(in.Nick) || len(in.Password) < 10 || len(in.Password) > 128 {
		return 0, errDenied
	}
	if op == "register" {
		if in.Email != "" {
			addr, err := mail.ParseAddress(in.Email)
			if err != nil || addr.Address != in.Email || len(in.Email) > 254 {
				return 0, errDenied
			}
		}
		salt := []byte(secret(16))
		out.Recovery = secret(16)
		err := tx.QueryRowContext(ctx, `INSERT INTO accounts(nick,email,salt,password_hash,recovery_hash)
   VALUES($1,nullif($2,''),$3,$4,$5) RETURNING id,nick,CASE WHEN $6 THEN avatar ELSE '' END`, in.Nick, in.Email, salt, derive(in.Password, salt), digest(out.Recovery), in.Device == "").Scan(&uid, &out.Nick, &out.Avatar)
		return uid, err
	}
	var salt, hash, recovery []byte
	err := tx.QueryRowContext(ctx, `SELECT id,nick,salt,password_hash,recovery_hash,CASE WHEN $2 THEN avatar ELSE '' END FROM accounts
  WHERE lower(nick)=lower($1) FOR UPDATE`, in.Nick, in.Device == "" && op == "login").Scan(&uid, &out.Nick, &salt, &hash, &recovery, &out.Avatar)
	if err == sql.ErrNoRows {
		derive(in.Password, make([]byte, 32))
		return 0, errDenied
	}
	if err != nil {
		return 0, err
	}
	if op == "login" {
		if !equal(hash, derive(in.Password, salt)) {
			return 0, errDenied
		}
		return uid, nil
	}
	if !equal(recovery, digest(strings.ToLower(in.Recovery))) {
		return 0, errDenied
	}
	out.Recovery = secret(16)
	salt = []byte(secret(16))
	if _, err = tx.ExecContext(ctx, "UPDATE accounts SET salt=$2,password_hash=$3,recovery_hash=$4 WHERE id=$1", uid, salt, derive(in.Password, salt), digest(out.Recovery)); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE account_id=$1", uid); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM pair_requests WHERE approved_by=$1", uid)
	return uid, err
}

func issue(ctx context.Context, tx *sql.Tx, in request, uid int64, out *result) error {
	out.Token = secret(32)
	if in.Device == "" {
		_, err := tx.ExecContext(ctx, "INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '30 days')", digest(out.Token), uid)
		if err == nil {
			out.Role, err = staffRole(ctx, tx, uid)
		}
		return err
	}
	device := digest(in.Device)
	// Serialize first-owner selection and refuse a silent account swap on a save slot.
	if err := tx.QueryRowContext(ctx, `INSERT INTO consoles(device,owner_id) VALUES($1,$2)
 ON CONFLICT(device) DO UPDATE SET device=excluded.device RETURNING owner_id=$2`, device, uid).Scan(&out.Owner); err != nil {
		return err
	}
	var linked int64
	var slot int
	err := tx.QueryRowContext(ctx, `SELECT slot,account_id FROM profile_links WHERE device=$1 AND (slot=$2 OR account_id=$3)
 ORDER BY account_id=$3 DESC LIMIT 1`, device, in.Slot, uid).Scan(&slot, &linked)
	switch {
	case err == sql.ErrNoRows:
		if _, err = tx.ExecContext(ctx, "INSERT INTO profile_links(device,slot,account_id) VALUES($1,$2,$3)", device, in.Slot, uid); err != nil {
			return err
		}
	case err != nil:
		return err
	case linked != uid:
		return linkConflict("account")
	case slot != in.Slot:
		return linkConflict("slot:" + strconv.Itoa(slot))
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM pair_requests WHERE device=$1 AND slot=$2", device, in.Slot); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sessions(digest,account_id,device,slot,expires)
 VALUES($1,$2,$3,$4,now()+interval '90 days')
 ON CONFLICT(device,slot) DO UPDATE SET digest=excluded.digest,expires=excluded.expires`, digest(out.Token), uid, device, in.Slot)
	return err
}

func action(ctx context.Context, tx *sql.Tx, op string, in request, out *result) error {
	if in.Slot < 0 || in.Slot >= 4 || in.Device != "" && !keyRE.MatchString(in.Device) {
		return errDenied
	}
	var uid int64
	var err error
	switch op {
	case "register", "login", "recover":
		uid, err = authenticate(ctx, tx, op, in, out)
		if err != nil {
			return err
		}
		return issue(ctx, tx, in, uid, out)
	case "reset":
		// A factory reset signs out every player of the console. Only the console
		// knows its installation key, and it forgets the key right after this.
		if in.Device == "" {
			return errDenied
		}
		return removeConsole(ctx, tx, digest(in.Device))
	case "start":
		if in.Device == "" {
			return errDenied
		}
		out.Ticket = secret(32)
		out.Code = secret(4)
		_, err = tx.ExecContext(ctx, `INSERT INTO pair_requests(ticket,code_hash,device,slot) VALUES($1,$2,$3,$4)
   ON CONFLICT(device,slot) DO UPDATE SET ticket=excluded.ticket,code_hash=excluded.code_hash,
   approved_by=NULL,expires=excluded.expires`, digest(out.Ticket), digest(out.Code), digest(in.Device), in.Slot)
		return err
	case "poll", "finish":
		if in.Device == "" || !keyRE.MatchString(in.Ticket) {
			return errDenied
		}
		// Lock the account before consuming the ticket so recovery revokes pending approvals.
		// The console may finish on another player after a link conflict.
		err = tx.QueryRowContext(ctx, `SELECT a.id,a.nick FROM accounts a JOIN pair_requests p ON p.approved_by=a.id
   WHERE ticket=$1 AND device=$2 AND (slot=$3 OR $4) AND expires>now() FOR UPDATE OF a,p`,
			digest(in.Ticket), digest(in.Device), in.Slot, op == "finish").Scan(&uid, &out.Nick)
		if err == sql.ErrNoRows {
			var pending bool
			err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pair_requests WHERE ticket=$1 AND device=$2 AND slot=$3 AND expires>now())", digest(in.Ticket), digest(in.Device), in.Slot).Scan(&pending)
			if err == nil && pending && op == "poll" {
				return nil
			}
			return errDenied
		}
		if err != nil || op == "poll" {
			return err
		}
		if out.Nick != in.Nick {
			return errDenied
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM pair_requests WHERE ticket=$1", digest(in.Ticket)); err != nil {
			return err
		}
		return issue(ctx, tx, in, uid, out)
	case "admin", "developer", "usage", "store-analytics", "store-analytics-overview", "profile-activity", "me", "approve", "logout", "devices", "console-unlink", "console-name", "console-developer", "storage-preference", "enqueue", "accept", "reject", "cancel", "sync", "pending", "import", "package", "social", "links", "detach", "lobby", "award-art":
		if op == "links" && in.Device != "" {
			var linked bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM profile_links WHERE device=$1 AND slot=$2)", digest(in.Device), in.Slot).Scan(&linked); err != nil || !linked {
				return err
			}
		}
		if !keyRE.MatchString(in.Token) {
			return errDenied
		}
		var device []byte
		var slot sql.NullInt64
		err = tx.QueryRowContext(ctx, `SELECT a.id,a.nick,s.device,s.slot,coalesce(c.owner_id=a.id,false),
    CASE WHEN $2='me' AND s.slot IS NULL THEN a.avatar ELSE '' END
   FROM sessions s JOIN accounts a ON s.account_id=a.id LEFT JOIN consoles c ON c.device=s.device
   WHERE s.digest=$1 AND s.expires>now() FOR NO KEY UPDATE OF a,s`, digest(in.Token), op).Scan(&uid, &out.Nick, &device, &slot, &out.Owner, &out.Avatar)
		if err != nil {
			return err
		}
		if slot.Valid {
			if int64(in.Slot) != slot.Int64 || !equal(device, digest(in.Device)) {
				return errDenied
			}
		} else if in.Device != "" {
			return errDenied
		}
		if op != "me" && op != "logout" {
			// A test player plays Development builds and does nothing else.
			if test, err := isTestPlayer(ctx, tx, uid); err != nil || test {
				if err == nil && op != "sync" {
					err = errDenied
				}
				return err
			}
		}
		if op == "award-art" {
			if !slot.Valid || in.Device == "" {
				return errDenied
			}
			return deviceAwardArt(ctx, tx, uid, in, out)
		}
		if op == "profile-activity" {
			if slot.Valid || in.Nick != "" {
				return errDenied
			}
			return privateProfileActivity(ctx, tx, uid, out)
		}
		if op == "usage" {
			return usageReport(ctx, tx, uid, in, out)
		}
		if op == "store-analytics" || op == "store-analytics-overview" {
			if slot.Valid {
				return errDenied
			}
			if op == "store-analytics-overview" {
				return storeAnalyticsOverview(ctx, tx, uid, in.Period, out)
			}
			return storeAnalytics(ctx, tx, uid, in, out)
		}
		if op == "developer" {
			if slot.Valid {
				return errDenied
			}
			return developerProject(ctx, tx, uid, in, out)
		}
		if op == "admin" {
			if slot.Valid {
				return errDenied
			}
			return adminAction(ctx, tx, uid, in, out)
		}
		if op == "me" && !slot.Valid {
			if out.Role, err = staffRole(ctx, tx, uid); err != nil {
				return err
			}
		}
		if op != "me" && op != "logout" && op != "approve" {
			if op == "lobby" {
				if in.serviceOp != "" {
					return developmentRequest(ctx, tx, uid, in, out)
				}
				if err = checkDevelopment(ctx, tx, uid, in); err != nil {
					return err
				}
				if strings.HasPrefix(in.Action, "cloud") {
					return cloud(ctx, tx, uid, in, out)
				}
				if strings.HasPrefix(in.Action, "data") {
					return errDenied
				}
				if instanceAction(in.Action) {
					return instanceAuthorization(ctx, tx, uid, in, out)
				}
				if queueAction(in.Action) {
					return authorizeQueue(in, uid, out)
				}
				if strings.HasPrefix(in.Action, "session") {
					return authorizeSession(ctx, tx, uid, in, out)
				}
				if retiredWorldAction(in.Action) {
					return errWorldRetired
				}
				if legacyLobbyAction(in.Action) {
					return errLobbyRetired
				}
				return errConflict
			}
			if op == "console-unlink" {
				if slot.Valid {
					return errDenied
				}
				return unlinkFromWeb(ctx, tx, uid, in, out)
			}
			if op == "links" || op == "detach" {
				return unlink(ctx, tx, uid, device, op, in, out)
			}
			if op == "social" && in.Action == "awards" {
				return listAwards(ctx, tx, uid, in.Cursor, !slot.Valid, out)
			}
			if op == "sync" && slot.Valid && in.Pull {
				if err := syncAwards(ctx, tx, uid, in, out); err != nil {
					return err
				}
			}
			if op == "social" {
				if err := social(ctx, tx, uid, in, out); err != nil {
					return err
				}
				if slot.Valid && (in.Action == "status" || in.Action == "play") {
					return syncPlayTime(ctx, tx, uid, device, in, out)
				}
				return nil
			}
			if op == "sync" && slot.Valid && in.Action == "home" {
				if err := syncPlayTime(ctx, tx, uid, device, in, out); err != nil {
					return err
				}
				if err := heartbeat(ctx, tx, uid, true, out); err != nil {
					return err
				}
			}
			return companion(ctx, tx, uid, device, op, in, out)
		}
		if op == "logout" {
			_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=$1", digest(in.Token))
		} else if op == "approve" {
			if slot.Valid {
				return errDenied
			}
			err = tx.QueryRowContext(ctx, `UPDATE pair_requests SET approved_by=$1 WHERE code_hash=$2 AND expires>now()
   AND approved_by IS NULL RETURNING approved_by`, uid, digest(strings.ToLower(in.Code))).Scan(&uid)
		}
		return err
	}
	return errDenied
}

func writeWebSessionCookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Secure: true, HttpOnly: true, Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: age})
}

type storeDispatcher func(context.Context, json.RawMessage) (int64, error)

func identity(db *sql.DB, matches *hub, cloudRPC ...func(context.Context, request) (result, error)) http.Handler {
	return identityWithBuildStorage(db, matches, dispatchStore, privateBuildStore(), cloudRPC...)
}

func identityWithBuildStorage(db *sql.DB, matches *hub, publish storeDispatcher, store githubBuilds, cloudRPC ...func(context.Context, request) (result, error)) http.Handler {
	return identityWithCatalog(db, matches, publish, store, configuredSignedCatalogReader().admitInstall, cloudRPC...)
}

func identityWithCatalog(db *sql.DB, matches *hub, publish storeDispatcher, store githubBuilds, admitInstall func(context.Context, request) error, cloudRPC ...func(context.Context, request) (result, error)) http.Handler {
	catalogSlots := make(chan struct{}, 4)
	uploadLimit := int64(0)
	if store.buildStorageReady() {
		uploadLimit = sourceBlobLimit
	}
	matchHost := os.Getenv("MATCH_HOST")
	var budget limiter
	workers := make(chan struct{}, 4)
	settings := accountSettingsHTTP(db, &budget, workers)
	cloudConsole := developmentCloudConsole(db, &budget)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		op := r.PathValue("op")
		serviceOp := r.PathValue("service")
		if serviceOp != "" {
			if serviceOp != "preflight" && serviceOp != "lobby" {
				http.NotFound(w, r)
				return
			}
			op = "lobby"
		}
		switch op {
		case "cloud-data-console":
			cloudConsole(w, r)
			return
		case "account-settings", "account-profile", "account-password":
			settings(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		send := func(status int, v result) {
			w.WriteHeader(status)
			encoder := json.NewEncoder(w)
			encoder.SetEscapeHTML(false)
			encoder.Encode(v)
		}
		fail := func(status int, msg string) { send(status, result{Error: msg}) }
		actual := r.Header.Get("Content-Type")
		expected := "application/json"
		boundary := ""
		if op == "import" {
			expected = "application/octet-stream"
			if media, params, err := mime.ParseMediaType(actual); err == nil && media == "multipart/form-data" {
				boundary = params["boundary"]
				if len(boundary) < 1 || len(boundary) > 70 {
					fail(400, "Invalid multipart upload.")
					return
				}
				expected = actual
			}
		}
		if actual != expected || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			fail(403, "forbidden")
			return
		}
		var in request
		if op == "import" {
			c, err := r.Cookie(cookieName)
			if err != nil || !keyRE.MatchString(c.Value) {
				fail(401, "denied")
				return
			}
			select {
			case workers <- struct{}{}:
				defer func() { <-workers }()
			default:
				fail(429, "busy")
				return
			}
			in.Console, err = strconv.ParseInt(r.URL.Query().Get("console"), 10, 64)
			if err != nil || in.Console < 1 {
				fail(400, "console")
				return
			}
			if query := r.URL.Query(); query.Has("storage_target") {
				if values := query["storage_target"]; len(values) != 1 || !validStorageTarget(values[0]) {
					fail(400, errBadStorageTarget.Error())
					return
				} else {
					in.StorageTarget = &values[0]
				}
			}
			if err := readJavaImport(w, r, boundary, &in); err != nil {
				if errors.Is(err, errJavaImportSize) {
					fail(413, "Java import or image exceeds the size limit.")
				} else {
					fail(422, "Invalid Java import media.")
				}
				return
			}
		} else {
			limit := int64(16 << 10)
			if op == "award-art" {
				limit = 512
			}
			if op == "lobby" {
				limit = 28 << 10
			}
			if op == "developer" {
				limit = 52 << 10 // Enough for two 4000-byte descriptions after JSON escaping.
			}
			if op == "sync" {
				limit = 52 << 10 // Console inventory and optional display titles.
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
			dec.DisallowUnknownFields()
			if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF {
				fail(400, "invalid")
				return
			}
		}
		if (serviceOp != "") != (in.ServiceBuild != "") {
			fail(400, "invalid service scope")
			return
		}
		in.serviceOp = serviceOp
		in.sourceUploadLimit = uploadLimit
		in.java = r.URL.Query().Get("java") == "1"
		in.placement = r.URL.Query().Get("placement") == "1"
		in.gamePrefs = r.URL.Query().Get("gameprefs") == "1"
		in.javaIcons = r.URL.Query().Get("javaicon") == "1"
		in.PrivateTests = r.URL.Query().Get("tests") == "1"
		in.testLease = r.URL.Query().Get("testlease") == "1"
		if in.Device == "" {
			in.Token = ""
			if c, err := r.Cookie(cookieName); err == nil {
				in.Token = c.Value
			}
		}
		who := "session:" + in.Token
		if in.Token == "" {
			who = "device:" + in.Device
		}
		allowed := true
		switch op {
		case "me", "poll", "social", "devices", "sync", "logout":
		case "lobby":
			if in.Action == "gameRPC" {
				allowed = budget.allow("call:"+in.Game+":"+who, 300)
			} else if in.Action == "sessionJoin" {
				allowed = budget.allow("join:"+who, 120)
			}
		case "login", "recover":
			allowed = budget.allow("nick:"+strings.ToLower(in.Nick), 20)
		case "register":
			allowed = budget.allow("register", 120) // new accounts have no identity yet
		case "start":
			allowed = budget.allow(who, 120) && budget.allow("start", 1200)
		default:
			allowed = budget.allow(who, 120)
		}
		if !allowed {
			fail(429, "busy")
			return
		}
		if op == "register" || op == "login" || op == "recover" {
			select {
			case workers <- struct{}{}:
				defer func() { <-workers }()
			default:
				fail(429, "busy")
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if op == "lobby" && in.Action == "gameRPC" {
			if len(cloudRPC) == 0 || cloudRPC[0] == nil {
				fail(403, "denied")
				return
			}
			out, e := cloudRPC[0](ctx, in)
			switch {
			case e == nil:
				send(200, out)
			case errors.Is(e, clouddata.ErrDenied), errors.Is(e, errDenied):
				fail(403, "denied")
			case errors.Is(e, clouddata.ErrConflict), errors.Is(e, errCallRefused):
				fail(409, "conflict")
			case errors.Is(e, clouddata.ErrQuota):
				fail(429, "busy")
			default:
				fail(422, "module unavailable")
			}
			return
		}
		if op == "enqueue" && (in.Operation == "install" || in.Operation == "update") {
			// Do not fetch catalog documents for strangers or hold a database lock
			// across upstream I/O. action() rechecks the session and link under lock.
			if in.Device != "" || !keyRE.MatchString(in.Token) {
				fail(401, "denied")
				return
			}
			var linked bool
			err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM sessions s JOIN profile_links l ON l.account_id=s.account_id JOIN consoles c ON c.device=l.device
    WHERE s.digest=$1 AND s.slot IS NULL AND s.device IS NULL AND s.expires>now() AND c.number=$2)`, digest(in.Token), in.Console).Scan(&linked)
			if err != nil {
				fail(503, "unavailable")
				return
			}
			if !linked {
				fail(401, "denied")
				return
			}
			select {
			case catalogSlots <- struct{}{}:
			default:
				fail(429, "busy")
				return
			}
			err = admitInstall(ctx, in)
			<-catalogSlots
			if errors.Is(err, errCatalogEditionChanged) {
				fail(http.StatusPreconditionFailed, err.Error())
				return
			}
			if err != nil {
				fail(503, "The signed Store catalog is unavailable.")
				return
			}
		}
		tx, err := db.BeginTx(ctx, nil)
		var out result
		if err == nil {
			defer tx.Rollback()
			err = action(ctx, tx, op, in, &out)
			if err == nil {
				err = tx.Commit()
			}
		}
		if err != nil {
			var pg *pq.Error
			var link linkConflict
			var awardGate *achievementReviewIncomplete
			var needSpace *insufficientInstallSpace
			switch {
			case errors.As(err, &link):
				send(409, result{Error: "conflict", Code: string(link)})
			case errors.As(err, &needSpace):
				fail(http.StatusInsufficientStorage, needSpace.Error())
			case errors.Is(err, errGameStorageConflict):
				fail(409, err.Error())
			case errors.Is(err, errBadStorageTarget):
				fail(400, err.Error())
			case errors.Is(err, errPlacementUnsupported), errors.Is(err, errPlacementVolume), errors.Is(err, errAlreadyInstalled), errors.Is(err, errGameStorageUnavailable):
				fail(422, err.Error())
			case errors.Is(err, errJavaMediaCapacity), errors.Is(err, errTesterCapacity), errors.Is(err, errTesterInvite), errors.Is(err, errTestInviteLimit), errors.Is(err, errTestBuildSigning), errors.Is(err, errTestTarget):
				fail(409, err.Error())
			case errors.Is(err, currentGameSDKRequired), errors.Is(err, errAchievementReviewManifest), errors.Is(err, errAchievementReviewGoal), errors.As(err, &awardGate):
				fail(422, err.Error())
			case errors.Is(err, errStaffAccount):
				fail(404, err.Error())
			case errors.Is(err, errLastAdmin):
				fail(409, err.Error())
			case errors.Is(err, errWorldRetired):
				fail(http.StatusGone, errWorldRetired.Error())
			case errors.Is(err, errLobbyRetired):
				fail(http.StatusGone, errLobbyRetired.Error())
			case errors.Is(err, errPublishUnavailable):
				fail(503, "GitHub Store publishing is not configured")
			case errors.Is(err, errDenied) || errors.Is(err, sql.ErrNoRows):
				fail(401, "denied")
			case errors.Is(err, errConflict) || errors.As(err, &pg) && pg.Code == "23505":
				fail(409, "conflict")
			default:
				log.Print("identity transaction failed")
				fail(503, "unavailable")
			}
			return
		}
		if op == "usage" && in.Game != "" && len(out.Usage) == 1 {
			g := &out.Usage[0]
			if g.Realm == "" || g.Services != nil && g.Services.Scope != nil && g.Services.Scope.Sessions == scopeAvailable {
				matches.liveServices(g)
			}
		}
		if op == "admin" && nodeAction(in.Action) {
			if err := matches.serversAfter(ctx, matchHost, &out); err != nil {
				fail(503, "unavailable")
				return
			}
		}
		if out.cost != (consumption{}) {
			matches.usage.record(in.Game, 0, out.cost)
		}
		if op == "admin" && (in.Action == "publish" || in.Action == "publishListing") {
			if out.storeDispatchAt.IsZero() {
				fail(503, "Release dispatch unavailable")
				return
			}
			run, err := publish(r.Context(), out.Admin)
			if err != nil {
				log.Print(err)
				fail(502, "GitHub did not confirm the release request. Check the workflow, then retry.")
				return
			}
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			if err := recordStoreWorkflowRun(ctx, db, in.Job, run, out.storeDispatchAt); err != nil {
				fail(503, "GitHub started the workflow but the run could not be recorded")
				return
			}
			out.Admin = nil
		}
		if op == "lobby" && instanceAction(in.Action) {
			if err := matches.instanceRequest(ctx, in, &out); err != nil {
				switch {
				case errors.Is(err, errInstanceDenied):
					fail(403, "instance denied")
				case errors.Is(err, errInstanceQuota):
					fail(429, "instance quota")
				case errors.Is(err, errInstanceStopped), errors.Is(err, errConflict):
					fail(409, "instance unavailable")
				default:
					fail(503, "instance starting or unavailable")
				}
				return
			}
			if out.Ticket != "" {
				out.destination(matchHost, 0)
			}
		}
		if op == "lobby" && queueAction(in.Action) {
			if err := matches.queueRequest(ctx, in, &out); err != nil {
				if errors.Is(err, errQueueUnavailable) {
					fail(409, "matchmaking unavailable")
				} else if errors.Is(err, errConflict) {
					fail(409, "queue conflict")
				} else {
					fail(503, "queue unavailable")
				}
				return
			}
			if out.Ticket != "" {
				out.destination(matchHost, 0)
			}
		}
		if op == "lobby" && strings.HasPrefix(in.Action, "session") {
			if err := matches.sessionRequest(ctx, in, &out); err != nil {
				fail(409, "session unavailable")
				return
			}
			if out.Ticket != "" {
				out.destination(matchHost, 0)
			}
		}
		if in.Device == "" && (out.Token != "" || op == "logout") {
			age := 30 * 86400
			if op == "logout" {
				age = -1
			}
			writeWebSessionCookie(w, out.Token, age)
			out.Token = ""
		}
		if op == "package" {
			if out.private {
				out.payload, err = fetchTest(r.Context(), in.Game, in.Code)
				if err != nil {
					fail(503, "private build unavailable")
					return
				}
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(out.payload)))
			w.Write(out.payload)
			return
		}
		send(200, out)
	})
}

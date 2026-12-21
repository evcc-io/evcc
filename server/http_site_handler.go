package server

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/backup"
	"github.com/evcc-io/evcc/core"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/server/assets"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/encode"
	"github.com/evcc-io/evcc/util/jq"
	"github.com/evcc-io/evcc/util/logstash"
	"github.com/gorilla/mux"
	"github.com/itchyny/gojq"
	"golang.org/x/text/language"
)

var ignoreState = []string{"releaseNotes"} // excessive size

// limits for the unauthenticated jq parameter of the state endpoint
const (
	maxJqQueryLen    = 8192        // maximum length of the jq query
	maxJqDuration    = time.Second // maximum jq evaluation time
	maxJqResultBytes = 1 << 20     // maximum size of the encoded jq result
)

// getPreferredLanguage returns the preferred language as two letter code
func getPreferredLanguage(header string) string {
	languages, _, err := language.ParseAcceptLanguage(header)
	if err != nil || len(languages) == 0 {
		return "en"
	}

	base, _ := languages[0].Base()
	return base.String()
}

// globalsJsHandler serves version and ui customization as window.evcc globals
func globalsJsHandler(custom Customization) http.HandlerFunc {
	globals := struct {
		Version    string `json:"version"`
		Commit     string `json:"commit"`
		CustomCss  bool   `json:"customCss"`
		CustomLogo bool   `json:"customLogo"`
		Brand      string `json:"customBrand"`
		Website    string `json:"customWebsite"`
		Email      string `json:"customEmail"`
		Phone      string `json:"customPhone"`
		Theme      string `json:"customTheme"`
		ExtTitle   string `json:"customExtTitle"`
	}{
		Version:    util.Version,
		Commit:     util.Commit,
		CustomCss:  custom.Css != "",
		CustomLogo: custom.LogoLight != "",
		Brand:      custom.Brand,
		Website:    custom.Website,
		Email:      custom.Email,
		Phone:      custom.Phone,
		Theme:      custom.Theme,
		ExtTitle:   custom.ExtTitle,
	}

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")

		if _, err := w.Write([]byte("window.evcc = ")); err != nil {
			return
		}
		if err := json.NewEncoder(w).Encode(globals); err != nil {
			log.ERROR.Println("httpd: failed to render globals:", err.Error())
		}
	}
}

func indexHandler(custom Customization) http.HandlerFunc {
	name := cmp.Or(custom.Brand, "evcc")

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		w.Header().Set("Pragma", "no-cache")

		indexTemplate, err := fs.ReadFile(assets.Web, "index.html")
		if err != nil {
			log.FATAL.Print("httpd: failed to load embedded template:", err.Error())
			log.FATAL.Print("Make sure templates are included using the `release` build tag or use `make build`")
			w.WriteHeader(http.StatusNotFound)
			return
		}

		t, err := template.New("evcc").Delims("[[", "]]").Parse(string(indexTemplate))
		if err != nil {
			log.FATAL.Fatal("httpd: failed to create main page template:", err.Error())
		}

		defaultLang := getPreferredLanguage(r.Header.Get("Accept-Language"))

		if err := t.Execute(w, map[string]any{
			"Version":     util.Version,
			"DefaultLang": defaultLang,
			"Name":        name,
		}); err != nil {
			log.ERROR.Println("httpd: failed to render main page:", err.Error())
		}
	}
}

func manifestHandler(custom Customization) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(assets.Web, "meta/site.webmanifest")
		if err != nil {
			http.NotFound(w, r)
			return
		}

		var manifest map[string]any
		if err := json.Unmarshal(b, &manifest); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if custom.Brand != "" {
			manifest["name"] = custom.Brand
			manifest["short_name"] = custom.Brand
		}

		if custom.Icon != "" {
			manifest["icons"] = []map[string]string{
				{"src": "android-chrome-512x512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
				{"src": "android-chrome-512x512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
			}
		}

		w.Header().Set("Content-Type", "application/manifest+json")
		b, _ = json.Marshal(manifest)
		_, _ = w.Write(b)
	}
}

// jsonHandler is a middleware that decorates responses with JSON and CORS headers
func jsonHandler(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		h.ServeHTTP(w, r)
	})
}

func jsonWrite(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

// jsonWriteLimited writes data as json, failing if the encoded result exceeds limit bytes.
// Encoding into a buffer keeps oversized results from reaching the client at all.
func jsonWriteLimited(w http.ResponseWriter, data any, limit int) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(data); err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	if buf.Len() > limit {
		jsonError(w, http.StatusBadRequest, errors.New("result too large"))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	buf.WriteTo(w)
}

func jsonError(w http.ResponseWriter, status int, err error) {
	w.WriteHeader(status)
	jsonWrite(w, util.ErrorAsJson(err))
}

func handler[T any](conv func(string) (T, error), set func(T) error, get func() T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)

		val, err := conv(vars["value"])
		if err == nil {
			err = set(val)
		}

		if err != nil {
			jsonError(w, errorStatus(err), err)
			return
		}

		jsonWrite(w, get())
	}
}

// errorStatus maps a setting rejected by the current state to conflict
func errorStatus(err error) int {
	if errors.Is(err, core.ErrOptimizerAutomatic) {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

// ptrHandler updates pointer api
func ptrHandler[T any](conv func(string) (T, error), set func(*T) error, get func() *T) http.HandlerFunc {
	return handler(func(s string) (*T, error) {
		var val *T
		v, err := conv(s)
		if err == nil {
			val = &v
		} else if s == "" {
			err = nil
		}
		return val, err
	}, set, get)
}

// floatHandler updates float-param api
func floatHandler(set func(float64) error, get func() float64) http.HandlerFunc {
	return handler(parseFloat, set, get)
}

// floatPtrHandler updates float-pointer api
func floatPtrHandler(set func(*float64) error, get func() *float64) http.HandlerFunc {
	return ptrHandler(parseFloat, set, get)
}

// intHandler updates int-param api
func intHandler(set func(int) error, get func() int) http.HandlerFunc {
	return handler(strconv.Atoi, set, get)
}

// countries where exporting grid-charged battery energy forfeits feed-in remuneration or is prohibited
// (DE: §19 EEG, FR: EDF OA, US: NEM 3.0, AT: OeMAG/DSO contracts)
var gridDischargeRestricted = []string{"DE", "FR", "US", "AT"}

// batteryGridDischargeHandler updates battery grid discharge. Enabling requires force=true unless the country rules it out.
func batteryGridDischargeHandler(site site.API) http.HandlerFunc {
	set := boolHandler(site.SetBatteryGridDischarge, site.GetBatteryGridDischarge)
	return func(w http.ResponseWriter, r *http.Request) {
		if v, _ := strconv.ParseBool(mux.Vars(r)["value"]); v && r.URL.Query().Get("force") != "true" {
			if c := site.GetCountry(); c == "" || slices.Contains(gridDischargeRestricted, c) {
				jsonError(w, http.StatusPreconditionRequired, errors.New("confirmation required, use force=true"))
				return
			}
		}
		set(w, r)
	}
}

// optimizerRiskProfileHandler updates the optimizer risk profile, DELETE removes it
func optimizerRiskProfileHandler(site site.API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var profile *api.RiskProfile

		if r.Method != http.MethodDelete {
			if err := jsonDecoder(r.Body).Decode(&profile); err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}
			if profile == nil {
				jsonError(w, http.StatusBadRequest, errors.New("missing risk profile"))
				return
			}
		}

		if err := site.SetOptimizerRiskProfile(profile); err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		jsonWrite(w, site.GetOptimizerRiskProfile())
	}
}

// boolHandler updates bool-param api
func boolHandler(set func(bool) error, get func() bool) http.HandlerFunc {
	return handler(strconv.ParseBool, set, get)
}

// stringHandler updates string-param api
func stringHandler(set func(string) error, get func() string) http.HandlerFunc {
	return handler(func(s string) (string, error) { return s, nil }, set, get)
}

// durationHandler updates duration-param api
func durationHandler(set func(time.Duration) error, get func() time.Duration) http.HandlerFunc {
	return handler(util.ParseDuration, set, get)
}

// getHandler returns api results
func getHandler[T any](get func() T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		jsonWrite(w, get())
	}
}

// callHandler invokes an api function without result
func callHandler(fun func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fun()
		jsonWrite(w, nil)
	}
}

// updateSmartCostLimit sets the smart cost limit globally. Loadpoints under
// optimizer control are skipped, the request fails only if none accepted it.
func updateSmartCostLimit(site site.API, setLimit func(loadpoint.API, *float64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)
		var val *float64

		if r.Method != http.MethodDelete {
			f, err := parseFloat(vars["value"])
			if err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}

			val = &f
		}

		if err := setLoadpointsLimit(site, setLimit, val); err != nil {
			jsonError(w, errorStatus(err), err)
			return
		}

		jsonWrite(w, val)
	}
}

// setLoadpointsLimit applies a limit to all loadpoints that accept it
func setLoadpointsLimit(site site.API, setLimit func(loadpoint.API, *float64) error, val *float64) error {
	var applied bool
	var lastErr error

	for _, lp := range site.ActiveLoadpoints() {
		if err := setLimit(lp, val); err != nil {
			lastErr = err
		} else {
			applied = true
		}
	}

	if applied {
		return nil
	}

	return lastErr
}

// updateBatteryMode sets the external battery mode
func updateBatteryMode(site site.API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)
		var val api.BatteryMode

		if r.Method != http.MethodDelete {
			s, err := api.BatteryModeString(vars["value"])
			if err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}

			val = s
		}

		site.SetBatteryModeExternal(val)

		jsonWrite(w, site.GetBatteryModeExternal())
	}
}

// stateHandler returns the combined state
func stateHandler(cache *util.ParamCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cache.State(encode.NewEncoder(encode.WithDuration()))
		for _, k := range ignoreState {
			delete(res, k)
		}

		if q := r.URL.Query().Get("jq"); q != "" {
			q = strings.TrimPrefix(q, ".result")

			if len(q) > maxJqQueryLen {
				jsonError(w, http.StatusBadRequest, errors.New("jq: query too long"))
				return
			}

			query, err := gojq.Parse(q)
			if err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}

			b, err := json.Marshal(res)
			if err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}

			// the query is attacker-controlled, so bound evaluation time and result size
			ctx, cancel := context.WithTimeout(r.Context(), maxJqDuration)
			defer cancel()

			res, err := jq.QueryContext(ctx, query, b)
			if err != nil {
				status := http.StatusBadRequest
				if ctx.Err() != nil {
					status = http.StatusServiceUnavailable
				}
				jsonError(w, status, err)
				return
			}

			jsonWriteLimited(w, res, maxJqResultBytes)
			return
		}

		jsonWrite(w, res)
	}
}

// tariffHandler returns the configured tariff
func tariffHandler(site site.API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)
		val := vars["tariff"]

		tariff, err := api.TariffUsageString(val)
		if err != nil {
			jsonError(w, http.StatusNotFound, err)
			return
		}

		t := site.GetTariff(tariff)
		if t == nil {
			jsonError(w, http.StatusNotFound, errors.New("tariff not available"))
			return
		}

		rates, err := t.Rates()
		if err != nil {
			jsonError(w, http.StatusNotFound, err)
			return
		}

		res := struct {
			Rates api.Rates `json:"rates"`
		}{
			Rates: rates,
		}

		jsonWrite(w, res)
	}
}

// socketHandler attaches websocket handler to uri
func socketHandler(hub *SocketHub) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hub.ServeWebsocket(w, r)
	}
}

func logAreasHandler(w http.ResponseWriter, r *http.Request) {
	jsonWrite(w, logstash.Areas())
}

func clearCacheHandler(w http.ResponseWriter, r *http.Request) {
	util.ResetCached()
	jsonWrite(w, "OK")
}

func logHandler(w http.ResponseWriter, r *http.Request) {
	a := r.URL.Query()["area"]
	l := logstash.LogLevelToThreshold(r.URL.Query().Get("level"))

	var count int
	if v := r.URL.Query().Get("count"); v != "" {
		count, _ = strconv.Atoi(v)
	}

	log := logstash.All(a, l, count)

	if r.URL.Query().Get("format") == "txt" {
		filename := "evcc-" + time.Now().Format("20060102-150405") + `-` + strings.ToLower(l.String()) + ".log"
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)

		for _, s := range log {
			if _, err := w.Write([]byte(s)); err != nil {
				return
			}
		}

		return
	}

	jsonWrite(w, log)
}

func getBackup() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := settings.Persist(); err != nil {
			http.Error(w, "Synching DB failed", http.StatusInternalServerError)
			return
		}

		filename := "evcc-backup-" + time.Now().Format("2006-01-02--15-04") + ".db"

		password := headerPassword(r, backupPasswordHeader)
		if _, ok := r.Header[backupPasswordHeader]; ok && password == "" {
			http.Error(w, "Backup password must not be empty", http.StatusBadRequest)
			return
		}
		if password != "" {
			filename += ".age"
		}

		// large databases outlast the server's write timeout
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

		tmpFile, err := os.CreateTemp("", "evcc-backup-*.db")
		if err != nil {
			http.Error(w, "Creating backup failed", http.StatusInternalServerError)
			return
		}
		tmpName := tmpFile.Name()
		tmpFile.Close()
		defer os.Remove(tmpName)

		if err := db.Backup(r.Context(), tmpName); err != nil {
			http.Error(w, "Backup failed", http.StatusInternalServerError)
			return
		}

		f, err := os.Open(tmpName)
		if err != nil {
			http.Error(w, "Opening backup failed", http.StatusInternalServerError)
			return
		}
		defer f.Close()

		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)

		if password != "" {
			err = encryptBackup(w, f, password)
		} else {
			_, err = io.Copy(w, f)
		}
		if err != nil {
			// the response has started, abort it so the client does not keep an incomplete file
			panic(http.ErrAbortHandler)
		}
	}
}

const (
	backupPasswordHeader = "X-Backup-Password"
	backupMagic          = "age-encryption.org/v1\n"
	// scrypt cost 2^16 allocates 64 MiB, the next step is too tight for 512 MB devices
	backupWorkFactor = 16
	// accepts files written by the age cli
	backupMaxWorkFactor = 18
)

var errBackupPassword = errors.New("backup password missing or invalid")

// encryptBackup copies src to w as password protected age file
func encryptBackup(w io.Writer, src io.Reader, password string) error {
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	recipient.SetWorkFactor(backupWorkFactor)

	enc, err := age.Encrypt(w, recipient)
	// key derivation memory is not needed anymore, small devices can't wait for the gc
	debug.FreeOSMemory()
	if err != nil {
		return err
	}

	if _, err := io.Copy(enc, src); err != nil {
		return err
	}

	// writes the final chunk, without it restore rejects the file as truncated
	return enc.Close()
}

// decryptBackup returns the plain content of r, which is either an age file or a plain database
func decryptBackup(r io.Reader, password string) (io.Reader, error) {
	br := bufio.NewReader(r)
	if head, _ := br.Peek(len(backupMagic)); string(head) != backupMagic {
		return br, nil
	}

	if password == "" {
		return nil, errBackupPassword
	}

	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, err
	}
	identity.SetMaxWorkFactor(backupMaxWorkFactor)

	defer debug.FreeOSMemory()

	res, err := age.Decrypt(br, identity)
	if _, ok := errors.AsType[*age.NoIdentityMatchError](err); ok {
		return nil, errBackupPassword
	}

	return res, err
}

// createLocalDatabaseBackup creates a local backup in case of catastrophic error in reset or restore
func createLocalDatabaseBackup(ctx context.Context) error {
	return db.Backup(ctx, db.FilePath()+".bak")
}

func restoreDatabase(shutdown func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// large databases outlast the server's read and write timeouts
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})

		// cap upload size to bound disk usage, 1 MiB spare for multipart and encryption overhead
		r.Body = http.MaxBytesReader(w, r.Body, 257<<20)

		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "Failed to parse form: "+err.Error(), http.StatusBadRequest)
			return
		}

		var tmpName string

		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, "Upload failed", http.StatusBadRequest)
				return
			}

			switch part.FormName() {
			case "file":
				src, err := decryptBackup(part, headerPassword(r, backupPasswordHeader))
				if err != nil {
					// browsers only read the response once the upload is complete
					_, _ = io.Copy(io.Discard, r.Body)
					if errors.Is(err, errBackupPassword) {
						http.Error(w, "Backup password missing or invalid", http.StatusUnprocessableEntity)
						return
					}
					backupError(w, http.StatusBadRequest, backup.ErrInvalidBackup)
					return
				}

				tmpFile, err := os.CreateTemp("", "evcc-restore-*.db")
				if err != nil {
					part.Close()
					http.Error(w, "Failed to create temp file", http.StatusInternalServerError)
					return
				}
				tmpName = tmpFile.Name()
				defer os.Remove(tmpName)

				_, copyErr := io.Copy(tmpFile, src)
				closeErr := tmpFile.Close()
				part.Close()
				if copyErr != nil || closeErr != nil {
					http.Error(w, "Upload failed", http.StatusBadRequest)
					return
				}

			default:
				part.Close()
			}
		}

		if tmpName == "" {
			http.Error(w, "Missing file", http.StatusBadRequest)
			return
		}

		// unpack compressed backups, reject anything that is not a database
		dbName, err := decodeBackup(tmpName)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, backup.ErrInvalidBackup) {
				status = http.StatusBadRequest
			}
			backupError(w, status, err)
			return
		}
		defer os.RemoveAll(filepath.Dir(dbName))

		settings.Persist()

		// create local backup before overwriting
		if err := createLocalDatabaseBackup(r.Context()); err != nil {
			http.Error(w, "Backup failed", http.StatusInternalServerError)
			return
		}

		if err := db.Restore(r.Context(), dbName); err != nil {
			http.Error(w, "Restore failed", http.StatusInternalServerError)
			return
		}

		// close DB so the WAL is checkpointed into the main file before shutdown
		// hooks (e.g. settings.Persist) can overwrite the restored content
		if err := db.Close(); err != nil {
			http.Error(w, "DB close failed", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)
		// flush before shutdown, the process may exit before the handler returns
		_ = http.NewResponseController(w).Flush()
		shutdown()
	}
}

// decodeBackup unpacks the plain or compressed backup file into a new temp directory
// and returns the path of the database
func decodeBackup(name string) (string, error) {
	src, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer src.Close()

	dir, err := os.MkdirTemp("", "evcc-restore-*")
	if err != nil {
		return "", err
	}

	dbName := filepath.Join(dir, "evcc.db")
	if err := backup.Decode(src, dbName); err != nil {
		os.RemoveAll(dir)
		return "", err
	}

	return dbName, nil
}

func resetDatabase(shutdown func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Sessions bool `json:"sessions"`
			Settings bool `json:"settings"`
			Remote   bool `json:"remote"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		settings.Persist()

		if err := createLocalDatabaseBackup(r.Context()); err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}

		if req.Sessions {
			query := db.Instance.Exec("DELETE FROM sessions")
			if query.Error != nil {
				jsonError(w, http.StatusInternalServerError, query.Error)
				return
			}
		}

		if req.Settings {
			tables := []string{"settings", "configs", "caches", "meters", "meters_daily", "meters_flows_daily"}

			for _, table := range tables {
				if err := db.Instance.Exec("DELETE FROM " + table).Error; err != nil {
					jsonError(w, http.StatusInternalServerError, err)
					return
				}
			}
		}

		if req.Remote {
			for _, key := range []string{keys.Remote, keys.RemoteClients, keys.RemoteLastSeen} {
				if err := settings.Delete(key); err != nil {
					jsonError(w, http.StatusInternalServerError, err)
					return
				}
			}
		}

		// close db connection to avoid on-shutdown writes
		if err := db.Close(); err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
		// flush before shutdown, the process may exit before the handler returns
		_ = http.NewResponseController(w).Flush()
		shutdown()
	}
}

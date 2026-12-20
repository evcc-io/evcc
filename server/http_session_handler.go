package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util/export"
	"github.com/evcc-io/evcc/util/export/csv"
	"github.com/evcc-io/evcc/util/export/xlsx"
	"github.com/evcc-io/evcc/util/locale"
	"github.com/gorilla/mux"
	"golang.org/x/text/language"
)

// jsonAttachment writes res as json with download headers
func jsonAttachment(w http.ResponseWriter, res any, filename string) {
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.json"`)
	jsonWrite(w, res)
}

// exportResult writes res to w as format (csv|xlsx) with download headers.
func exportResult(ctx context.Context, w http.ResponseWriter, format string, res export.Writer, filename string) {
	if format == "xlsx" {
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.xlsx"`)
	} else {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.csv"`)
	}

	var ww export.RowWriter
	var err error
	if format == "xlsx" {
		ww, err = xlsx.New(ctx, w)
	} else {
		ww, err = csv.New(ctx, w)
	}
	if err == nil {
		err = res.Write(ww)
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// sessionHandler returns the list of charging sessions
func sessionHandler(w http.ResponseWriter, r *http.Request) {
	if db.Instance == nil {
		jsonError(w, http.StatusBadRequest, errors.New("database offline"))
		return
	}

	var res session.Sessions

	tx := db.Instance.Where("charged_kwh>=0.05")

	filename := "session"
	if year := r.URL.Query().Get("year"); year != "" {
		y, err := strconv.Atoi(year)
		if err != nil || y <= 2000 {
			jsonError(w, http.StatusBadRequest, fmt.Errorf("invalid year: %s", year))
			return
		}

		filename += "-" + strconv.Itoa(y)
		from := time.Date(y, 1, 1, 0, 0, 0, 0, time.Local)
		to := from.AddDate(1, 0, 0)

		if month := r.URL.Query().Get("month"); month != "" {
			m, err := strconv.Atoi(month)
			if err != nil || m < 1 || m > 12 {
				jsonError(w, http.StatusBadRequest, fmt.Errorf("invalid month: %s", month))
				return
			}

			filename += fmt.Sprintf("-%02d", m)
			from = time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.Local)
			to = from.AddDate(0, 1, 0)
		}

		// created is stored as text with its utc offset, compare instants
		tx = tx.Where("unixepoch(created) >= ? AND unixepoch(created) < ?", from.Unix(), to.Unix())
	} else if r.URL.Query().Get("month") != "" {
		jsonError(w, http.StatusBadRequest, errors.New("month requires year"))
		return
	}

	// TODO support other databases than Sqlite
	if txn := tx.Order("unixepoch(created) DESC, id DESC").Find(&res); txn.Error != nil {
		jsonError(w, http.StatusInternalServerError, txn.Error)
		return
	}

	// prepare data
	for i, s := range res {
		if s.Odometer != nil {
			odo := math.Round(*s.Odometer*10) / 10
			res[i].Odometer = &odo
		}
	}

	format := r.URL.Query().Get("format")

	if format == "json" {
		jsonAttachment(w, res, filename)
		return
	}

	if format == "csv" || format == "xlsx" {
		lang := r.URL.Query().Get("lang")
		if lang == "" {
			// get request language
			lang = r.Header.Get("Accept-Language")
			if tags, _, err := language.ParseAcceptLanguage(lang); err == nil && len(tags) > 0 {
				lang = tags[0].String()
			}
		}

		ctx := context.WithValue(context.Background(), locale.Locale, lang)
		exportResult(ctx, w, format, &res, filename)
		return
	}

	jsonWrite(w, res)
}

// deleteSessionHandler removes session in sessions table with given id
func deleteSessionHandler(w http.ResponseWriter, r *http.Request) {
	if db.Instance == nil {
		jsonError(w, http.StatusBadRequest, errors.New("database offline"))
		return
	}

	var res session.Sessions

	vars := mux.Vars(r)
	id := vars["id"]

	if txn := db.Instance.Table("sessions").Delete(&res, id); txn.Error != nil {
		jsonError(w, http.StatusBadRequest, txn.Error)
		return
	}

	jsonWrite(w, res)
}

// updateSessionHandler updates the data of an existing session
func updateSessionHandler(w http.ResponseWriter, r *http.Request) {
	if db.Instance == nil {
		jsonError(w, http.StatusBadRequest, errors.New("database offline"))
		return
	}

	id := mux.Vars(r)["id"]

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// only update fields present in the request; a null value clears the column
	updates := map[string]any{}
	if v, ok := body["vehicle"]; ok {
		updates["vehicle"] = v
	}
	if v, ok := body["loadpoint"]; ok {
		updates["loadpoint"] = v
	}
	if v, ok := body["odometer"]; ok {
		updates["odometer"] = v
	}

	if len(updates) == 0 {
		jsonError(w, http.StatusBadRequest, errors.New("nothing to update"))
		return
	}

	if txn := db.Instance.Table("sessions").Where("id = ?", id).Updates(updates); txn.Error != nil {
		jsonError(w, http.StatusBadRequest, txn.Error)
		return
	}
}

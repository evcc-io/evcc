// Command generate converts a Par14a-Database release into par14a_<year>.json, e.g. go run ./generate -year 2027
package main

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/evcc-io/evcc/tariff/par14a"
	_ "modernc.org/sqlite"
)

const releaseURL = "https://github.com/the78mole/Par14a-Database/releases/download/daten-%d/par14a_%d.sqlite"

func main() {
	year := flag.Int("year", 2027, "data year")
	file := flag.String("file", "", "local sqlite file instead of downloading the release")
	out := flag.String("out", "", "output file, par14a_<year>.json by default")
	flag.Parse()

	if *out == "" {
		*out = fmt.Sprintf("par14a_%d.json", *year)
	}

	path := *file
	if path == "" {
		var err error
		if path, err = download(*year); err != nil {
			log.Fatal(err)
		}
		defer os.Remove(path)
	}

	data, err := convert(path)
	if err != nil {
		log.Fatal(err)
	}

	if err := os.WriteFile(*out, data, 0o644); err != nil {
		log.Fatal(err)
	}
}

func fetch(uri string) ([]byte, error) {
	resp, err := http.Get(uri)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", uri, resp.Status)
	}

	return io.ReadAll(resp.Body)
}

// download fetches the release database and verifies its published checksum
func download(year int) (string, error) {
	uri := fmt.Sprintf(releaseURL, year, year)

	db, err := fetch(uri)
	if err != nil {
		return "", err
	}

	sum, err := fetch(uri + ".sha256")
	if err != nil {
		return "", err
	}

	want, _, _ := strings.Cut(strings.TrimSpace(string(sum)), " ")
	if got := sha256.Sum256(db); hex.EncodeToString(got[:]) != want {
		return "", fmt.Errorf("checksum mismatch: %s", uri)
	}

	path := filepath.Join(os.TempDir(), filepath.Base(uri))
	return path, os.WriteFile(path, db, 0o644)
}

func convert(path string) ([]byte, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	meta := make(map[string]string)
	rows, err := db.Query(`SELECT schluessel, wert FROM meta`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		meta[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ops, err := operators(db)
	if err != nil {
		return nil, err
	}

	// one operator per line keeps data updates reviewable
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "{\n%q: %q,\n%q: %s,\n%q: %q,\n%q: [\n", "version", meta["version"], "year", meta["jahr"], "license", meta["lizenz"], "operators")
	for i, op := range ops {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(op); err != nil {
			return nil, err
		}
		buf.Write(bytes.TrimSpace(b.Bytes()))
		if i < len(ops)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString("]\n}\n")

	// round trip guards against generating data the package cannot load
	var res par14a.Data
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		return nil, err
	}
	if err := res.Validate(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func operators(db *sql.DB) ([]par14a.Operator, error) {
	rows, err := db.Query(`SELECT v.vnb_id, v.name, p.status, p.std_arbeitspreis_ct_kwh, p.m2_arbeitspreis_ct_kwh,
		p.m3_ht_ct_kwh, p.m3_st_ct_kwh, p.m3_nt_ct_kwh
		FROM preisblatt p JOIN vnb v USING (vnb_id)
		WHERE p.std_arbeitspreis_ct_kwh IS NOT NULL
		ORDER BY v.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []par14a.Operator
	for rows.Next() {
		var (
			op         par14a.Operator
			m2         sql.NullFloat64
			ht, st, nt sql.NullFloat64
		)
		if err := rows.Scan(&op.ID, &op.Name, &op.Status, &op.Standard, &m2, &ht, &st, &nt); err != nil {
			return nil, err
		}

		if m2.Valid {
			op.Module2 = &m2.Float64
		}
		if ht.Valid && st.Valid && nt.Valid {
			op.Module3 = &par14a.Module3{HT: ht.Float64, ST: st.Float64, NT: nt.Float64}
		}

		res = append(res, op)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i, op := range res {
		if op.Module3 == nil {
			continue
		}
		if err := windows(db, op.ID, op.Module3); err != nil {
			return nil, err
		}
		// sheets without time windows cannot be applied
		if op.Module3.Quarters == [4]par14a.Quarter{} {
			res[i].Module3 = nil
		}
	}

	return res, nil
}

// windows fills the HT/NT ranges per quarter in fixed zone hour syntax
func windows(db *sql.DB, id string, m3 *par14a.Module3) error {
	rows, err := db.Query(`SELECT quartal, stufe, von, bis FROM m3_zeitfenster WHERE vnb_id = ? ORDER BY quartal, stufe, von`, id)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			quarter        int
			tier, from, to string
		)
		if err := rows.Scan(&quarter, &tier, &from, &to); err != nil {
			return err
		}

		// 00:00 as end means end of day
		if to == "24:00" {
			to = "00:00"
		}

		ranges := []string{from + "-" + to}
		// split windows passing midnight, e.g. 23:00-06:45
		if to != "00:00" && from >= to {
			ranges = []string{from + "-00:00", "00:00-" + to}
		}

		q := &m3.Quarters[quarter-1]
		target := &q.HT
		if tier == "NT" {
			target = &q.NT
		}

		for _, r := range ranges {
			if *target != "" {
				*target += ","
			}
			*target += r
		}
	}

	return rows.Err()
}

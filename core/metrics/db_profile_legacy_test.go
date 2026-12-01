package metrics

// TEMPORARY: SQL profile queries as before the Go bucketing, reference for TestProfileMatchesLegacy.
// Delete together with that test once the time zone work is merged.

import (
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/jinzhu/now"
)

func legacyEnergyProfileFiltered(entity entity, from time.Time, weekday *int, percentile float64) (*[96]float64, error) {
	database, err := db.Instance.DB()
	if err != nil {
		return nil, err
	}

	args := []any{entity.Id, from.Unix()}

	var weekdayFilter string
	if weekday != nil {
		weekdayFilter = ` AND CAST(strftime('%w', ts, 'unixepoch', 'localtime') AS INTEGER) = ?`
		args = append(args, *weekday)
	}

	slots := `SELECT COALESCE(energy, 0) AS energy, strftime('%H:%M', ts, 'unixepoch', 'localtime') AS slot
		FROM meters
		WHERE meter = ? AND ts >= ? AND COALESCE(recovered, 0) <> 1` + weekdayFilter

	query := `WITH slots AS (` + slots + `)
		SELECT avg(energy) AS energy
		FROM slots
		GROUP BY slot
		ORDER BY slot ASC`

	if percentile > 0 {
		args = append(args, percentile)
		query = `WITH slots AS (` + slots + `), ranked AS (
			SELECT slot, energy,
				row_number() OVER (PARTITION BY slot ORDER BY energy) AS rn,
				? * (count(*) OVER (PARTITION BY slot) - 1) + 1 AS pos
			FROM slots
		)
		SELECT sum(energy * (1 - abs(rn - pos))) AS energy
		FROM ranked
		WHERE abs(rn - pos) < 1
		GROUP BY slot
		ORDER BY slot ASC`
	}

	rows, err := database.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make([]float64, 0, 96)

	for rows.Next() {
		var val float64

		if err := rows.Scan(&val); err != nil {
			return nil, err
		}

		res = append(res, val)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(res) != 96 {
		return nil, ErrIncomplete
	}

	return (*[96]float64)(res), nil
}

func legacyEnergyProfileTemperatureBinned(entity entity) (map[int]map[int]float64, error) {
	database, err := db.Instance.DB()
	if err != nil {
		return nil, err
	}

	from := now.BeginningOfDay().AddDate(-1, 0, 0).Unix()

	slots := `SELECT (CAST(strftime('%H', m.ts, 'unixepoch', 'localtime') AS INTEGER) * 4 +
		CAST(strftime('%M', m.ts, 'unixepoch', 'localtime') AS INTEGER) / 15) AS slot_idx,
		CAST(round(t.temperature) AS INTEGER) AS temp_bin,
		m.energy AS energy
	FROM meters m
	JOIN tariffs t ON m.ts = t.ts
	WHERE m.meter = ? AND m.ts >= ? AND COALESCE(m.recovered, 0) <> 1
		AND m.energy IS NOT NULL AND t.temperature IS NOT NULL`

	args := []any{entity.Id, from}

	query := `WITH slots AS (` + slots + `)
		SELECT slot_idx, temp_bin, avg(energy) AS energy
		FROM slots
		GROUP BY slot_idx, temp_bin
		HAVING count(*) >= 2`

	if percentile := profilePercentile(); percentile > 0 {
		args = append(args, percentile)
		query = `WITH slots AS (` + slots + `), ranked AS (
			SELECT slot_idx, temp_bin, energy,
				row_number() OVER (PARTITION BY slot_idx, temp_bin ORDER BY energy) AS rn,
				count(*) OVER (PARTITION BY slot_idx, temp_bin) AS cnt,
				? * (count(*) OVER (PARTITION BY slot_idx, temp_bin) - 1) + 1 AS pos
			FROM slots
		)
		SELECT slot_idx, temp_bin, sum(energy * (1 - abs(rn - pos))) AS energy
		FROM ranked
		WHERE cnt >= 2 AND abs(rn - pos) < 1
		GROUP BY slot_idx, temp_bin`
	}

	rows, err := database.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[int]map[int]float64)

	for rows.Next() {
		var slotIdx int
		var tempBin int
		var energy float64

		if err := rows.Scan(&slotIdx, &tempBin, &energy); err != nil {
			return nil, err
		}

		if res[slotIdx] == nil {
			res[slotIdx] = make(map[int]float64)
		}
		res[slotIdx][tempBin] = energy
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return res, nil
}

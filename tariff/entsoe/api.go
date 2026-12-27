// Package entsoe implements a minimalized version of the European Network of Transmission System Operators for Electricity's
// Transparency Platform API (https://transparency.entsoe.eu)
package entsoe

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/dylanmei/iso8601"
	"github.com/evcc-io/evcc/util/request"
	"github.com/samber/lo"
)

const (
	// BaseURI is the root path that the API is accessed from.
	BaseURI = "https://web-api.tp.entsoe.eu/api"

	// numericDateFormat is a time.Parse compliant formatting string for the numeric date format used by entsoe get requests.
	numericDateFormat = "200601021504"
)

var ErrInvalidData = errors.New("invalid data received")

// DayAheadPricesRequest constructs a new DayAheadPricesRequest.
func DayAheadPricesRequest(domain string, duration time.Duration) *http.Request {
	now := time.Now().Truncate(time.Hour)

	params := url.Values{
		"DocumentType": {string(ProcessTypeDayAhead)},
		"In_Domain":    {domain},
		"Out_Domain":   {domain},
		// PeriodStart/PeriodEnd must be UTC: the numeric date format carries no timezone.
		"PeriodStart": {now.UTC().Format(numericDateFormat)},
		"PeriodEnd":   {now.Add(duration).UTC().Format(numericDateFormat)},
	}

	uri := BaseURI + "?" + params.Encode()
	req, _ := request.New(http.MethodGet, uri, nil, request.AcceptXML)

	return req
}

// Rate defines the per-unit Value over a period of time spanning Start and End.
type Rate struct {
	Start time.Time
	End   time.Time
	Value float64
}

// GetTsPriceData accepts a set of TimeSeries data entries, and
// returns a sorted array of Rate based on the timestamp of each data entry.
func GetTsPriceData(ts []TimeSeries, resolution ResolutionType) ([]Rate, error) {
	// ENTSO-E may publish multiple TimeSeries for the same interval, distinguished by
	// classificationSequence position; keep only the lowest position per interval.
	type interval struct {
		start, end time.Time
	}

	best := make(map[interval]TimeSeriesPeriod)
	position := make(map[interval]int)

	for _, ts := range ts {
		if unit := ts.PriceMeasureUnitName; unit != "MWH" {
			return nil, fmt.Errorf("%w: invalid unit: %s", ErrInvalidData, unit)
		}

		for _, period := range ts.Period {
			if period.Resolution != resolution {
				continue
			}

			key := interval{period.TimeInterval.Start.Time, period.TimeInterval.End.Time}

			if pos, ok := position[key]; !ok || ts.ClassificationSequenceAttributeInstanceComponentPosition < pos {
				best[key] = period
				position[key] = ts.ClassificationSequenceAttributeInstanceComponentPosition
			}
		}
	}

	var res []Rate
	for _, period := range best {
		data, err := ExtractPeriodPriceData(&period)
		if err != nil {
			return nil, err
		}

		res = append(res, data...)
	}

	if len(res) == 0 {
		return nil, fmt.Errorf("no data for resolution: %v", resolution)
	}

	return res, nil
}

// ExtractPeriodPriceData massages the given Period data set to provide Rate entries with associated start and end timestamps.
func ExtractPeriodPriceData(period *TimeSeriesPeriod) ([]Rate, error) {
	data := make([]Rate, 0, len(period.Point))

	duration, err := iso8601.ParseDuration(string(period.Resolution))
	if err != nil {
		return nil, err
	}

	switch period.Resolution {
	case ResolutionHour, ResolutionHalfHour, ResolutionQuarterHour:
	default:
		return nil, fmt.Errorf("%w: invalid resolution: %v", ErrInvalidData, period.Resolution)
	}

	// DST transition days have 23 or 25 hours, so the point count is derived from
	// the period's time interval instead of assuming a fixed 24h day
	interval := period.TimeInterval.End.Time.Sub(period.TimeInterval.Start.Time)
	if interval <= 0 || interval%duration != 0 {
		return nil, fmt.Errorf("%w: invalid period interval: %v", ErrInvalidData, interval)
	}

	count := int(interval / duration)

	ts := period.TimeInterval.Start.Time
	points := lo.SliceToMap(period.Point, func(p Point) (int, Point) {
		return p.Position, p
	})

	for pos := 1; pos <= count; pos++ {
		var point Point
		for last := pos; last > 0; last-- {
			if p, ok := points[last]; ok {
				point = p
				break
			}
		}

		if point.Position == 0 {
			return nil, fmt.Errorf("%w: missing point at position: %d", ErrInvalidData, pos)
		}

		start := ts.Add(time.Duration(pos-1) * duration)

		d := Rate{
			Value: point.PriceAmount / 1e3, // Price/MWh to Price/kWh
			Start: start,
			End:   start.Add(duration),
		}

		data = append(data, d)
	}

	return data, nil
}

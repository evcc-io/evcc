// Package demo simulates a household for demo mode.
// History and live values come from the same functions of time.
package demo

import (
	"math"
	"time"
)

const (
	latitude  = 50.0 // °N
	longitude = 10.0 // °E

	slotDuration = 15 * time.Minute
	slotHours    = 0.25

	feedin          = 0.08 // currency/kWh
	gridChargeLimit = 0.20 // battery charges from the grid at or below
)

// noise keys
const (
	kClear = iota + 1
	kCloud
	kBias
	kTemp
	kPrice
	kCo2
	kHome
	kHeat
	kFridge
	kDish
	kWash
	kDry
	kBike
	kNight
	kWind
	kHonda
	kTrip // one per car
)

// pv arrays: south roof, garage roof, balcony
var arrays = []struct {
	kwp, shift, winter float64 // peak offset in hours, share of the yield left in midwinter
}{
	{9, 0, 1},
	{6, 0.6, 0.6},
	{0.8, -1, 0.8},
}

// fridge, dishwasher, washing machine, dryer, e-bike
const consumers = 5

// rnd returns a uniform value in [0,1) that only depends on key and n
func rnd(key int, n int64) float64 {
	x := uint64(n) + uint64(key)*0x9E3779B97F4A7C15
	x = (x ^ x>>30) * 0xBF58476D1CE4E5B9
	x = (x ^ x>>27) * 0x94D049BB133111EB
	return float64((x^x>>31)>>11) / (1 << 53)
}

// smooth interpolates rnd between whole numbers
func smooth(key int, x float64) float64 {
	i := math.Floor(x)
	f := x - i
	f = f * f * (3 - 2*f)
	return rnd(key, int64(i))*(1-f) + rnd(key, int64(i)+1)*f
}

// curve interpolates between (hour, value) pairs
func curve(h float64, pts ...float64) float64 {
	for i := 2; i < len(pts); i += 2 {
		if h < pts[i] {
			return pts[i-1] + (pts[i+1]-pts[i-1])*(h-pts[i-2])/(pts[i]-pts[i-2])
		}
	}
	return pts[len(pts)-1]
}

func hour(t time.Time) float64 {
	return float64(t.Hour()) + float64(t.Minute())/60 + float64(t.Second())/3600
}

// day returns the number of the local day
func day(t time.Time) int64 {
	_, offset := t.Zone()
	return (t.Unix() + int64(offset)) / 86400
}

func weekend(t time.Time) bool {
	return t.Weekday() == time.Saturday || t.Weekday() == time.Sunday
}

// summer is 1 at midsummer and 0 at midwinter
func summer(t time.Time) float64 {
	return (1 + math.Cos(2*math.Pi*float64(t.YearDay()-172)/365)) / 2
}

// sun returns the clear sky power in kW per kWp, shift moves the peak
func sun(t time.Time, shift float64) float64 {
	u := t.UTC()
	doy := float64(u.YearDay())
	decl := -23.44 * math.Cos(2*math.Pi*(doy+10)/365) * math.Pi / 180
	half := math.Acos(-math.Tan(latitude*math.Pi/180)*math.Tan(decl)) * 12 / math.Pi // half day in hours
	h := hour(u) - (12 - longitude/15 + shift)                                       // since solar noon
	if math.Abs(h) >= half {
		return 0
	}
	yield := 4.3 + 2.7*math.Cos(2*math.Pi*(doy-172)/365) // kWh/kWp on a clear day
	// 0.52 is the mean of cos^1.8 over the day
	return yield * math.Pow(math.Cos(math.Pi/2*h/half), 1.8) / (2 * half * 0.52)
}

// clearness returns the day's share of the clear sky yield, similar on consecutive days
func clearness(t time.Time) float64 {
	d := day(t)
	u := 0.6*rnd(kClear, d) + 0.4*rnd(kClear, d-1)
	return min(1, max(0.08, 0.5+0.25*summer(t)+1.1*(u-0.5)))
}

// clearSky returns the power of array i in kW without clouds
func clearSky(i int, t time.Time) float64 {
	a := arrays[i]
	return a.kwp * sun(t, a.shift) * (a.winter + (1-a.winter)*summer(t))
}

// pv returns the power of array i in kW, clouds pass faster on unsettled days
func pv(i int, t time.Time) float64 {
	k := clearness(t)
	clouds := 1 + (0.2+1.2*(1-k))*(smooth(kCloud, float64(t.Unix())/1200)-0.5)
	return clearSky(i, t) * min(1, k*clouds)
}

// forecast returns the predicted pv power in kW: it knows the day but not its clouds
func forecast(t time.Time) float64 {
	var res float64
	for i := range arrays {
		res += clearSky(i, t)
	}
	return res * clearness(t) * (0.75 + 0.4*rnd(kBias, day(t)))
}

// temperature returns the outdoor temperature in °C
func temperature(t time.Time) float64 {
	h := hour(t.UTC()) + longitude/15
	return 10.5 - 9*math.Cos(2*math.Pi*float64(t.YearDay()-20)/365) +
		(2+3*summer(t))*math.Sin(2*math.Pi*(h-9)/24) +
		8*(smooth(kTemp, float64(t.Unix())/172800)-0.5)
}

// price returns the grid price in currency/kWh: peak in the evening, dip at noon.
// Most nights are cheap, in the cold season below the grid charging limit.
func price(t time.Time) float64 {
	night := func(d int64) float64 {
		if rnd(kNight, d) < 0.1 { // calm night
			return 0.35
		}
		return 0.3 * summer(t) * summer(t)
	}

	d := day(t)
	noon := 0.3 * (1 - 0.5*summer(t)*clearness(t))
	f := curve(hour(t), 0, night(d), 5, night(d), 7, .5, 8, .65, 9, .5, 12, noon, 17, .45, 19, 1, 20, .45, 24, night(d+1))
	res := 0.18 + 0.23*f + 0.02*(smooth(kPrice, float64(t.Unix())/3600)-0.5)
	return math.Round(1e3*res) / 1e3 // 0.1 ct
}

// co2 returns the grid emissions in g/kWh: a level that follows the wind
// over days, with a dip while the sun is up
func co2(t time.Time) float64 {
	h := float64(t.Unix()) / 3600
	wind := smooth(kWind, h/36)
	return (480 - 330*wind*wind) * (1 - min(0.7, 1.5*sun(t, 0)*clearness(t))) * (0.8 + 0.4*smooth(kCo2, h/2))
}

// cycle returns the progress 0..1 of an appliance run, or -1 when idle.
// The run happens on a share p of the days and starts between hour a and b.
func cycle(key int, t time.Time, p, a, b, dur float64) float64 {
	d := day(t)
	if rnd(key, d) >= p {
		return -1
	}
	x := (hour(t) - a - (b-a)*rnd(key, -d)) / dur
	if x < 0 || x >= 1 {
		return -1
	}
	return x
}

// wash returns the power share of a wash cycle, it heats at the start and before the end
func wash(x float64) float64 {
	switch {
	case x < 0:
		return 0
	case x < .25, x > .6 && x < .75:
		return 1
	default:
		return .08
	}
}

// consumer returns the power of consumer i in kW
func consumer(i int, t time.Time) float64 {
	switch i {
	case 0: // compressor runs every third slot
		if (t.Unix()/900+int64(3*rnd(kFridge, day(t))))%3 == 0 {
			return 0.11
		}
		return 0.02
	case 1:
		return 2 * wash(cycle(kDish, t, .85, 13, 20, 2.5))
	case 2:
		return 1.9 * wash(cycle(kWash, t, .7, 7, 11, 2))
	case 3: // follows the washing machine, more often in winter
		if rnd(kDry, day(t)) < 0.7-0.4*summer(t) && cycle(kWash, t.Add(-135*time.Minute), .7, 7, 11, 2.5) >= 0 {
			return 0.8
		}
	case 4:
		if x := cycle(kBike, t, .4, 17, 20, 3); x >= 0 {
			return 0.18 * (1 - 0.6*x)
		}
	}
	return 0
}

// home returns the household power in kW, consumers included
func home(t time.Time) float64 {
	h := hour(t)
	habits := curve(h, 0, 0, 6, 0, 7.5, .5, 9, .25, 12, .3, 12.5, 1.2, 13.5, .3, 17, .3, 19, .6, 21, .5, 23, .1, 24, 0)
	if weekend(t) {
		habits = curve(h, 0, 0, 7, 0, 9, .4, 11, .6, 12.5, .9, 14, .3, 18, .4, 19.5, .6, 22, .3, 24, 0)
	}

	// below 1 kW without the consumers
	res := 0.2 + 0.12*(1-summer(t)) + 0.38*habits*(0.6+0.8*smooth(kHome, float64(t.Unix())/2700))

	for i := range consumers {
		res += consumer(i, t)
	}
	return res
}

// heat returns the heat pump power in kW without boost: heating below 15°C, off in summer
func heat(t time.Time) float64 {
	return 0.11 * max(0, 15-temperature(t)) * (1 - summer(t)) * (0.8 + 0.4*smooth(kHeat, float64(t.Unix())/3600))
}

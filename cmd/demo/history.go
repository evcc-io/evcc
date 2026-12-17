package demo

import (
	"time"

	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	batteryCapacity   = 25.0 // kWh
	batteryPower      = 10.0 // kW
	batteryEfficiency = 0.92

	// kW: 6 A on one phase to 16 A on three
	minPower   = 6 * 0.23
	maxPower   = 3 * 16 * 0.23
	boostPower = 16 * 0.23
)

// shares the carport with the e-Golf. Offline vehicle, so no soc or odometer
const honda = "green Honda e"

type car struct {
	title, loadpoint string  // as in demo.sql
	capacity, usage  float64 // kWh, kWh/100km
	soc, odometer    float64
	away, night      bool // night: charge in the cheap hours
}

// run is an open charging session
type run struct {
	start, end                   time.Time
	energy, pv, battery, autarky float64 // kWh
	cost, co2                    float64 // currency, g
	slots                        int
	socStart                     *float64 // nil for the Honda e
}

type sim struct {
	soc      float64 // battery, %
	stock    stock
	tank     float64 // heat pump, °C
	boost    bool
	cars     [2]car
	runs     [2]run
	sessions []session.Session
}

// slot holds the average power of one slot in kW and the state at its start
type slot struct {
	pv                      [3]float64
	consumer                [consumers]float64
	lp                      [3]float64
	home, charge, discharge float64
	grid                    float64 // import positive
	soc, tank               float64
	carSoc                  [2]*float64 // nil when away
}

// stock is the PV share, price and CO2 per kWh of the energy stored in the battery
type stock struct {
	pv, price, co2 float64
}

func newSim() *sim {
	return &sim{
		soc:   50,
		stock: stock{pv: 1, price: feedin},
		tank:  55,
		cars: [2]car{
			{title: "blue e-Golf", loadpoint: "Carport", capacity: 44, usage: 16, soc: 60, odometer: 31000},
			{title: "white Model 3", loadpoint: "Garage", capacity: 80, usage: 17, soc: 70, odometer: 12000},
		},
	}
}

// trip returns when car i is away on the day of t (local hours) and how far it goes
func trip(i int, t time.Time) (from, to, km float64) {
	d, wd := day(t), t.Weekday()
	r := func(n int64) float64 { return rnd(kTrip+i, 4*d+n) }

	switch {
	case i == 0 && !weekend(t): // commute
		return 7.25 + r(0)/2, 17 + r(1), 35 + 25*r(2)
	case i == 0 && r(3) < .35:
		return 10, 15, 20 + 60*r(2)
	case i == 1 && (wd == time.Tuesday || wd == time.Thursday): // office days
		return 8, 18, 80 + 40*r(2)
	case i == 1 && wd == time.Saturday && r(3) < .4:
		return 9, 20, 180 + 200*r(2)
	}
	return 0, 0, 0
}

// step simulates the slot starting at t
func (s *sim) step(t time.Time) slot {
	res := slot{home: home(t), soc: s.soc, tank: s.tank}

	var solar float64
	for i := range arrays {
		res.pv[i] = pv(i, t)
		solar += res.pv[i]
	}
	for i := range consumers {
		res.consumer[i] = consumer(i, t)
	}

	h := hour(t)
	res.lp[2] = heat(t)
	surplus := solar - res.home - res.lp[2]

	// cars charge on surplus, or in the cheap hours once they run low
	var hold bool
	for i := range s.cars {
		c := &s.cars[i]

		from, to, km := trip(i, t)
		away := h >= from && h < to
		if away != c.away {
			s.close(i)
		}
		if c.away && !away {
			c.odometer += km
			c.soc = max(10, c.soc-km*c.usage/c.capacity) // charged on the way if required
		}
		if c.away = away; away {
			// the Honda e charges at the carport every couple of days while the e-Golf is out
			if d := day(t); i == 0 && rnd(kHonda, d) < .4 && h >= 9+4*rnd(kHonda, -d) && s.runs[0].energy < 6+20*rnd(kHonda, d) {
				res.lp[0] = max(minPower, min(maxPower, surplus))
				surplus -= res.lp[0]
			}
			continue
		}

		res.carSoc[i] = new(c.soc)

		if c.soc < 35 {
			c.night = true
		} else if c.soc >= 60 {
			c.night = false
		}

		var p float64
		switch {
		case c.night && h < 5 && h >= 3*rnd(kTrip+i, -day(t)): // start differs per night
			p, hold = maxPower, true
		case c.soc < 80 && surplus >= minPower:
			p = min(maxPower, surplus)
		}

		res.lp[i] = p
		c.soc += p * slotHours / c.capacity * 100
		surplus -= p
	}

	// heat pump boosts the tank on surplus
	if s.tank < 61 && surplus > boostPower-0.5 {
		s.boost = true
	} else if s.tank >= 64 || surplus < 1.5 {
		s.boost = false
	}
	if s.boost {
		res.lp[2] = boostPower
		s.tank += 0.4
	} else {
		s.tank = max(45, s.tank-0.1*res.lp[2])
	}

	// battery takes what is left, charges from the grid when cheap and holds while a car does
	net := solar - res.home - res.lp[0] - res.lp[1] - res.lp[2]
	if cheap := price(t) <= gridChargeLimit; cheap || net > 0 {
		res.charge = min(batteryPower, (100-s.soc)/100*batteryCapacity/slotHours/batteryEfficiency)
		if !cheap {
			res.charge = min(res.charge, net)
		}
		if in := res.charge * slotHours * batteryEfficiency; in > 0 {
			pv := max(0, min(net, res.charge)) / res.charge
			stored := s.soc / 100 * batteryCapacity
			mix := func(old, added float64) float64 { return (old*stored + added*in) / (stored + in) }

			// losses make a stored kWh dearer than a charged one
			s.stock = stock{
				pv:    mix(s.stock.pv, pv),
				price: mix(s.stock.price, (pv*feedin+(1-pv)*price(t))/batteryEfficiency),
				co2:   mix(s.stock.co2, (1-pv)*co2(t)/batteryEfficiency),
			}
		}
		s.soc += res.charge * slotHours * batteryEfficiency / batteryCapacity * 100
	} else if !hold {
		res.discharge = min(-net, batteryPower, max(0, s.soc-5)/100*batteryCapacity/slotHours)
		s.soc -= res.discharge * slotHours / batteryCapacity * 100
	}
	res.grid = res.charge - res.discharge - net

	// sessions: the house uses solar and battery first, the cars share the rest
	pvLeft := max(0, solar-res.home) * slotHours
	batteryLeft := max(0, res.discharge-max(0, res.home-solar)) * slotHours
	for i := range s.cars {
		p := res.lp[i]
		if p == 0 {
			continue
		}

		r := &s.runs[i]
		if r.slots == 0 {
			r.start, r.socStart = t, res.carSoc[i]
		}

		e := p * slotHours
		pv := min(e, pvLeft)
		pvLeft -= pv
		battery := min(e-pv, batteryLeft)
		batteryLeft -= battery
		grid := e - pv - battery

		r.energy += e
		r.pv += pv
		r.battery += battery
		r.autarky += pv + battery*s.stock.pv
		r.cost += pv*feedin + battery*s.stock.price + grid*price(t)
		r.co2 += battery*s.stock.co2 + grid*co2(t)
		r.slots++
		r.end = t.Add(slotDuration)
	}

	return res
}

// close turns the open run of loadpoint i into a session
func (s *sim) close(i int) {
	r := s.runs[i]
	s.runs[i] = run{}
	if r.energy < 0.1 {
		return
	}

	res := session.Session{
		Created:        r.start,
		Finished:       r.end,
		Loadpoint:      s.cars[i].loadpoint,
		Vehicle:        honda,
		ChargedEnergy:  r.energy,
		ChargeDuration: new(time.Duration(r.slots) * slotDuration),
		Autarky:        new(min(1, r.autarky/r.energy)),
		PvShare:        new(min(1, r.pv/r.energy)),
		BatteryShare:   new(min(1, r.battery/r.energy)),
		Price:          new(r.cost),
		PricePerKWh:    new(r.cost / r.energy),
		Co2PerKWh:      new(r.co2 / r.energy),
	}
	if r.socStart != nil {
		c := s.cars[i]
		res.Vehicle = c.title
		res.Odometer = new(c.odometer)
		res.SocStart = r.socStart
		res.SocEnd = new(c.soc)
	}

	s.sessions = append(s.sessions, res)
}

// rows of the metrics tables
type (
	meter struct {
		Meter                int
		Ts                   int64
		Energy, ReturnEnergy float64
		SocTemp              *float64
	}
	tariff struct {
		Ts                             int64
		Grid, Feedin, Co2, Temperature *float64
	}
)

// history simulates the year before now and stores energy, tariffs and sessions
func history(s *sim, now time.Time) error {
	var meters []meter
	var tariffs []tariff

	// no sql trace: the log would keep every value of the year in memory
	tx := db.Instance.Session(&gorm.Session{Logger: logger.Discard})

	// the current slot belongs to the live values
	end := now.Truncate(slotDuration)
	for t := end.AddDate(-1, 0, 0); t.Before(end); t = t.Add(slotDuration) {
		x := s.step(t)

		// in the order of the entities in demo.sql
		var id int
		put := func(power, returnPower float64, socTemp *float64) {
			id++
			meters = append(meters, meter{
				Meter: id, Ts: t.Unix(), Energy: power * slotHours, ReturnEnergy: returnPower * slotHours, SocTemp: socTemp,
			})
		}

		put(x.home, 0, nil)
		for _, p := range x.pv {
			put(p, 0, nil)
		}
		put(x.charge, x.discharge, &x.soc)
		for _, p := range x.consumer {
			put(p, 0, nil)
		}
		put(max(0, x.grid), max(0, -x.grid), nil)
		put(x.lp[0], 0, x.carSoc[0])
		put(x.lp[1], 0, x.carSoc[1])
		put(x.lp[2], 0, &x.tank)
		put(forecast(t), 0, nil)
		put(0, 0, new(temperature(t)))

		tariffs = append(tariffs, tariff{
			Ts: t.Unix(), Grid: new(price(t)), Feedin: new(feedin), Co2: new(co2(t)), Temperature: new(temperature(t)),
		})

		// store day by day, a year at once needs too much memory
		if len(tariffs) == 96 || !t.Add(slotDuration).Before(end) {
			if err := tx.Create(&meters).Error; err != nil {
				return err
			}
			if err := tx.Create(&tariffs).Error; err != nil {
				return err
			}
			meters, tariffs = meters[:0], tariffs[:0]
		}
	}

	for i := range s.cars {
		s.close(i)
	}

	return tx.Create(&s.sessions).Error
}

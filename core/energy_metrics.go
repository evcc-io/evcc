package core

// EnergyShares are the shares of a consumption by source, each between 0 and 1
type EnergyShares struct {
	Pv      float64 // solar energy used directly
	Battery float64 // home battery energy, whatever it was charged from
	Autarky float64 // solar energy, directly or via the home battery
}

// EnergyMetrics calculates stats about the charged energy and gives you details about price or co2s
type EnergyMetrics struct {
	totalKWh      float64      // Total amount of energy used (kWh)
	pvKWh         float64      // Solar energy used directly (kWh)
	batteryKWh    float64      // Home battery energy (kWh)
	autarkyKWh    float64      // Self-produced energy (kWh)
	price         *float64     // Total cost (Currency)
	co2           *float64     // Amount of emitted CO2 (gCO2eq)
	currentShares EnergyShares // Current shares of the consumption by source
	currentPrice  *float64     // Current price per kWh
	currentCo2    *float64     // Current co2 emissions
}

// SetEnvironment updates site information like source shares, price, co2 for use in later calculations
func (em *EnergyMetrics) SetEnvironment(shares EnergyShares, effPrice, effCo2 *float64) {
	em.currentShares = shares
	em.currentPrice = effPrice
	em.currentCo2 = effCo2
}

// Update sets the a new value for the total amount of charged energy and updated metrics based on environment values.
// It returns the added total and self-produced energy.
func (em *EnergyMetrics) Update(chargedKWh float64) (float64, float64) {
	added := chargedKWh - em.totalKWh
	// nothing changed or invalid lower value
	if added <= 0 {
		return 0, 0
	}
	em.totalKWh = chargedKWh
	em.pvKWh += added * em.currentShares.Pv
	em.batteryKWh += added * em.currentShares.Battery
	addedAutarky := added * em.currentShares.Autarky
	em.autarkyKWh += addedAutarky
	// optional values
	if em.currentPrice != nil {
		addedPrice := *em.currentPrice * added
		newPrice := addedPrice
		if em.price != nil {
			newPrice = *em.price + newPrice
		}
		em.price = &newPrice
	}
	if em.currentCo2 != nil {
		addedCo2 := *em.currentCo2 * added
		newCo2 := addedCo2
		if em.co2 != nil {
			newCo2 = *em.co2 + newCo2
		}
		em.co2 = &newCo2
	}
	return added, addedAutarky
}

// Reset sets all calculations to initial values
func (em *EnergyMetrics) Reset() {
	em.totalKWh = 0
	em.pvKWh = 0
	em.batteryKWh = 0
	em.autarkyKWh = 0
	em.price = nil
	em.co2 = nil
}

// TotalWh returns the total energy in Wh
func (em *EnergyMetrics) TotalWh() float64 {
	return em.totalKWh * 1e3
}

func (em *EnergyMetrics) share(kWh float64) float64 {
	if em.totalKWh == 0 {
		return 0
	}
	return kWh / em.totalKWh
}

// Autarky returns the share of self-produced energy, directly or via the home battery (0-1)
func (em *EnergyMetrics) Autarky() float64 {
	return em.share(em.autarkyKWh)
}

// PvShare returns the share of solar energy used directly (0-1)
func (em *EnergyMetrics) PvShare() float64 {
	return em.share(em.pvKWh)
}

// BatteryShare returns the share of home battery energy (0-1)
func (em *EnergyMetrics) BatteryShare() float64 {
	return em.share(em.batteryKWh)
}

// Price returns the total energy price in Currency
func (em *EnergyMetrics) Price() *float64 {
	if em.totalKWh == 0 || em.price == nil {
		return nil
	}
	return em.price
}

// PricePerKWh returns the average energy price in Currency
func (em *EnergyMetrics) PricePerKWh() *float64 {
	if em.totalKWh == 0 || em.price == nil {
		return nil
	}
	price := *em.price / em.totalKWh
	return &price
}

// Co2PerKWh returns the average co2 emissions per kWh
func (em *EnergyMetrics) Co2PerKWh() *float64 {
	if em.totalKWh == 0 || em.co2 == nil {
		return nil
	}
	co2 := *em.co2 / em.totalKWh
	return &co2
}

// Publish publishes metrics with a given prefix
func (em *EnergyMetrics) Publish(prefix string, p publisher) {
	p.publish(prefix+"Energy", em.TotalWh())
	p.publish(prefix+"Autarky", em.Autarky())
	p.publish(prefix+"PvShare", em.PvShare())
	p.publish(prefix+"BatteryShare", em.BatteryShare())
	p.publish(prefix+"PricePerKWh", em.PricePerKWh())
	p.publish(prefix+"Price", em.Price())
	p.publish(prefix+"Co2PerKWh", em.Co2PerKWh())
}

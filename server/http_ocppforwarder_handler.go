package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/evcc-io/evcc/charger/ocpp"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
)

// updateOcppForwarderHandler persists the OCPP forwarder rules, restoring masked
// secrets from the stored rules, and applies them at runtime.
func updateOcppForwarderHandler(w http.ResponseWriter, r *http.Request) {
	var rules []ocpp.ForwarderRule
	if err := json.NewDecoder(r.Body).Decode(&rules); err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// stored rules are not loaded when disabled, don't overwrite them
	if ocpp.Disabled() {
		jsonError(w, http.StatusBadRequest, ocpp.ErrDisabled)
		return
	}

	if err := validateForwarderRules(rules); err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	var stored []ocpp.ForwarderRule
	_ = settings.Json(keys.OcppForwarder, &stored) // without stored rules there is nothing to restore

	if err := restoreMaskedRules(stored, rules); err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	if err := settings.SetJson(keys.OcppForwarder, rules); err != nil {
		jsonError(w, http.StatusInternalServerError, err)
		return
	}
	ocpp.ApplyForwarderRules(rules)

	jsonWrite(w, true)
}

// validateForwarderRules checks the services of every station: each needs a URL and a known
// mode, at most one may go beyond reporting, and no two may reach the same upstream station.
func validateForwarderRules(rules []ocpp.ForwarderRule) error {
	beyondReport := make(map[string]string)
	reached := make(map[string]bool, len(rules))

	for _, r := range rules {
		switch {
		case !r.Valid():
			return fmt.Errorf("%s: unknown mode %q", r.StationID, r.Mode)
		case r.UpstreamURL == "":
			return fmt.Errorf("%s: service needs a URL", r.StationID)
		}

		if r.EffectiveMode() != ocpp.ForwarderModeReport {
			if other, ok := beyondReport[r.StationID]; ok {
				return fmt.Errorf("%s: only one service may go beyond reporting, but %s and %s do", r.StationID, other, r.UpstreamURL)
			}
			beyondReport[r.StationID] = r.UpstreamURL
		}

		// compare the stations the connections reach, an omitted station id being the charger's own
		key := r.StationID + "|" + r.ConnectionKey(r.StationID)
		if reached[key] {
			return fmt.Errorf("%s: the upstream station at %s is listed twice", r.StationID, r.UpstreamURL)
		}
		reached[key] = true
	}

	return nil
}

// restoreMaskedRules fills masked secrets of the submitted rules from the stored ones. Editing
// the upstream station id keeps the upstream, so its secrets still apply if the stored rule is
// unambiguous. Where no stored rule can be told, the save is rejected: the mask must not be
// stored, and sending the secret of another upstream or an empty one would break the connection.
func restoreMaskedRules(stored, submitted []ocpp.ForwarderRule) error {
	byKey := make(map[string]ocpp.ForwarderRule, len(stored))
	byURL := make(map[string][]ocpp.ForwarderRule, len(stored))
	for _, o := range stored {
		byKey[ruleKey(o)] = o

		url := ruleURLKey(o)
		byURL[url] = append(byURL[url], o)
	}

	for i := range submitted {
		if submitted[i].Password != masked && submitted[i].CaCert != masked {
			continue
		}

		o, ok := byKey[ruleKey(submitted[i])]
		if !ok {
			same := byURL[ruleURLKey(submitted[i])]
			if len(same) != 1 {
				return fmt.Errorf("%s: %s: enter the password and certificate again", submitted[i].StationID, submitted[i].UpstreamURL)
			}
			o = same[0]
		}

		if submitted[i].Password == masked {
			submitted[i].Password = o.Password
		}
		if submitted[i].CaCert == masked {
			submitted[i].CaCert = o.CaCert
		}
	}

	return nil
}

func ruleURLKey(r ocpp.ForwarderRule) string {
	return r.StationID + "|" + strings.TrimRight(r.UpstreamURL, "/")
}

func ruleKey(r ocpp.ForwarderRule) string {
	return ruleURLKey(r) + "|" + r.UpstreamStationID
}

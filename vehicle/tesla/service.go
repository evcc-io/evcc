package tesla

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/evcc-io/evcc/server/network"
	"github.com/evcc-io/evcc/server/service"
	"github.com/evcc-io/evcc/util"
	"golang.org/x/oauth2"
)

func init() {
	mux := http.NewServeMux()

	// virtual key link the user opens on the phone, derived from the domain registered with tesla
	mux.HandleFunc("GET /virtualkey", func(w http.ResponseWriter, req *http.Request) {
		res := []string{}
		if origin := network.PublicURL(); origin != "" {
			res = append(res, "https://tesla.com/_ak/"+strings.TrimPrefix(origin, "https://"))
		}
		_ = json.NewEncoder(w).Encode(res)
	})

	// vehicles of the connected account, empty until the user has logged in
	mux.HandleFunc("GET /vehicles", func(w http.ResponseWriter, req *http.Request) {
		res := []service.Option{}
		defer func() { _ = json.NewEncoder(w).Encode(res) }()

		ts, ok := sources.Load(req.URL.Query().Get("clientid"))
		if !ok {
			return
		}

		client, err := newClient(util.NewLogger("tesla"), ts.(oauth2.TokenSource))
		if err != nil {
			return
		}

		vehicles, err := client.Vehicles()
		if err != nil {
			return
		}

		for _, v := range vehicles {
			res = append(res, service.Option{Value: v.Vin, Label: v.DisplayName, Match: true})
		}
	})

	service.Register("tesla", mux)
}

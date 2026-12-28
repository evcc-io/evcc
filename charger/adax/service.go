package adax

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/evcc-io/evcc/server/service"
	"github.com/evcc-io/evcc/util"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rooms", getRooms)

	service.Register("adax", mux)
}

func roomOptions(rooms []Room) []service.Option {
	res := make([]service.Option, 0, len(rooms))
	for _, r := range rooms {
		// every room is a valid choice, a single one auto-fills the id
		res = append(res, service.Option{Value: strconv.FormatInt(r.ID, 10), Label: r.Name, Match: true})
	}
	return res
}

// getRooms lists the rooms of the account. The config UI polls while the
// credentials are typed, hence errors yield an empty list.
func getRooms(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	clientID, secret := q.Get("clientid"), q.Get("clientsecret")

	var rooms []Room
	if clientID != "" && secret != "" {
		log := util.NewLogger("adax").Redact(clientID, secret)

		var err error
		if rooms, err = NewAPI(log, baseURI, clientID, secret).Rooms(); err != nil {
			log.DEBUG.Printf("rooms: %v", err)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(roomOptions(rooms))
}

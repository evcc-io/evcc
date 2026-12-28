package adax

// Content is the response of the content endpoint
type Content struct {
	Rooms []Room
}

// Room is a heating zone, temperatures are °C x 100
type Room struct {
	ID                int64
	Name              string
	HeatingEnabled    *bool
	TargetTemperature *int64
	Temperature       *int64
}

type controlRequest struct {
	Rooms []controlRoom `json:"rooms"`
}

type controlRoom struct {
	ID             int64 `json:"id"`
	HeatingEnabled bool  `json:"heatingEnabled"`
}

type controlResponse struct {
	Rooms []struct {
		ID     int64
		Status string
	}
}

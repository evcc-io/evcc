package tasks

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire"
)

const Sma TaskType = "sma"

func init() {
	registry.Add(Sma, SMAHandlerFactory)
}

type SmaResult struct {
	Serial string
	Http   bool
}

func SMAHandlerFactory(conf map[string]any) (TaskHandler, error) {
	handler := SMAHandler{
		Timeout:  5 * time.Second,
		Password: "0000",
	}

	err := util.DecodeOther(conf, &handler)

	return &handler, err
}

type SMAHandler struct {
	mux      sync.Mutex
	handled  bool
	Timeout  time.Duration
	Password string
}

func (h *SMAHandler) httpAvailable(ip string) bool {
	uri := fmt.Sprintf("https://%s", ip)

	client := http.Client{
		Timeout: time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	resp, err := client.Get(uri)
	if err != nil {
		return false
	}

	resp.Body.Close()
	return true
}

// discover finds all devices on first call
func (h *SMAHandler) discover() ([]speedwire.Device, error) {
	h.mux.Lock()
	defer h.mux.Unlock()

	if h.handled {
		return nil, nil
	}

	conn, err := speedwire.Listen("")
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	h.handled = true

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	return conn.Discover(ctx)
}

func (h *SMAHandler) Test(log *util.Logger, in ResultDetails) (res []ResultDetails) {
	devices, err := h.discover()
	if err != nil {
		log.ERROR.Println("sma:", err)
		return nil
	}

	for _, device := range devices {
		res = append(res, ResultDetails{
			IP: device.Addr.IP.String(),
			SmaResult: &SmaResult{
				Serial: strconv.FormatInt(int64(device.ID.Serial), 10),
				Http:   h.httpAvailable(device.Addr.IP.String()),
			},
		})
	}

	return res
}

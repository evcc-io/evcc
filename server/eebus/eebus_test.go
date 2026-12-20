package eebus

import (
	"testing"

	eebusapi "github.com/enbility/eebus-go/api"
	eebusmocks "github.com/enbility/eebus-go/mocks"
	shipapi "github.com/enbility/ship-go/api"
	spineapi "github.com/enbility/spine-go/api"
	spinemocks "github.com/enbility/spine-go/mocks"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestConfig(t *testing.T) {
	conf := `
certificate:
  private: |
    -----BEGIN EC PRIVATE KEY-----
    MHcCfoo==
    -----END EC PRIVATE KEY-----
  public: |
    -----BEGIN CERTIFICATE-----
    MIIBbar=
    -----END CERTIFICATE-----
`

	var res Config
	require.NoError(t, yaml.Unmarshal([]byte(conf), &res))
}

// mockDevice implements Device for testing
type mockDevice struct{}

func (d *mockDevice) Connect(connected bool) {}
func (d *mockDevice) UseCaseEvent(_ spineapi.DeviceRemoteInterface, entity spineapi.EntityRemoteInterface, event eebusapi.EventType) {
}

var _ Device = (*mockDevice)(nil)

func TestReleaseDeviceKeepsTrust(t *testing.T) {
	dev := &mockDevice{}
	c := &EEBus{
		log:     util.NewLogger("test"),
		clients: map[string][]Device{"aabbcc": {dev}},
		service: eebusmocks.NewServiceInterface(t), // fails on any UnregisterRemoteService call
	}

	c.ReleaseDevice("aabbcc", dev)
	require.NotContains(t, c.clients, "aabbcc")
}

func TestHasUseCases(t *testing.T) {
	remote := func(ski string, useCases []model.UseCaseInformationDataType) spineapi.DeviceRemoteInterface {
		r := spinemocks.NewDeviceRemoteInterface(t)
		r.EXPECT().Ski().Return(ski).Maybe()
		r.EXPECT().UseCases().Return(useCases).Maybe()
		return r
	}

	local := spinemocks.NewDeviceLocalInterface(t)
	local.EXPECT().RemoteDevices().Return([]spineapi.DeviceRemoteInterface{
		remote("silent", nil),
		remote("announced", []model.UseCaseInformationDataType{{}}),
	})

	service := eebusmocks.NewServiceInterface(t)
	service.EXPECT().LocalDevice().Return(local)

	c := &EEBus{service: service}

	require.False(t, c.HasUseCases("silent"))
	require.True(t, c.HasUseCases("announced"))
	require.False(t, c.HasUseCases("unknown"))
}

// TestPairingDeniedOnlyWhenConfigured guards that an unknown ski is not denied
// while device configuration is still running- its device may register the ski
// moments later, and a denial locks the remote service out until the next restart.
func TestPairingDeniedOnlyWhenConfigured(t *testing.T) {
	identity := shipapi.NewServiceIdentity("aabbcc", "", "")
	detail := shipapi.NewConnectionStateDetail(shipapi.ConnectionStateReceivedPairingRequest, nil)

	service := eebusmocks.NewServiceInterface(t)
	c := &EEBus{
		log:     util.NewLogger("test"),
		clients: make(map[string][]Device),
		pending: make(map[string]shipapi.ServiceIdentity),
		service: service,
	}

	// still configuring - no CancelPairing expected
	c.ServicePairingDetailUpdate(identity, detail)
	require.Len(t, c.pending, 1)

	service.EXPECT().CancelPairing(identity).Once()
	c.configured = true
	c.ServicePairingDetailUpdate(identity, detail)
}

// TestConfigCompleteResolvesPending guards that a request left pending during
// configuration is denied afterwards unless its ski belongs to a configured device-
// ship-go keeps prolonging the pending handshake until somebody decides.
func TestConfigCompleteResolvesPending(t *testing.T) {
	identity := shipapi.NewServiceIdentity("aabbcc", "", "")

	newInstance := func(t *testing.T, clients map[string][]Device) *eebusmocks.ServiceInterface {
		service := eebusmocks.NewServiceInterface(t)
		instance = &EEBus{
			log:     util.NewLogger("test"),
			clients: clients,
			pending: map[string]shipapi.ServiceIdentity{identity.SKI: identity},
			service: service,
		}
		t.Cleanup(func() { instance = nil })
		return service
	}

	t.Run("unknown ski denied", func(t *testing.T) {
		service := newInstance(t, make(map[string][]Device))
		service.EXPECT().CancelPairing(identity).Once()

		ConfigComplete()
		require.True(t, instance.configured)
		require.Empty(t, instance.pending)
	})

	t.Run("configured ski kept", func(t *testing.T) {
		// no CancelPairing expected- the device registered its ski meanwhile
		newInstance(t, map[string][]Device{identity.SKI: {&mockDevice{}}})

		ConfigComplete()
		require.True(t, instance.configured)
	})
}

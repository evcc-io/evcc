package ssdp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const telemetry = `{
  "updatedAt": "2026-11-26T21:16:59.828Z",
  "vehicle": {
    "location": {"geometry": {"type": "Point", "coordinates": [5.1214, 52.0907]}},
    "preconditioning": {"airConditioning": {"status": "Enabled"}},
    "energies": [
      {
        "type": "Electric",
        "level": 49.0,
        "autonomy": 22,
        "extension": {"electric": {"charging": {"plugged": true, "status": "InProgress"}}}
      },
      {"type": "Fuel", "level": 48.0, "autonomy": 432}
    ],
    "odometer": {"mileage": 997.2}
  }
}`

func provider(t *testing.T, body string) *Provider {
	t.Helper()

	var res Telemetry
	require.NoError(t, json.Unmarshal([]byte(body), &res))

	return &Provider{statusG: func() (Telemetry, error) { return res, nil }}
}

func TestProvider(t *testing.T) {
	v := provider(t, telemetry)

	soc, err := v.Soc()
	require.NoError(t, err)
	assert.Equal(t, 49.0, soc, "electric level, not the fuel level")

	rng, err := v.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(22), rng)

	odo, err := v.Odometer()
	require.NoError(t, err)
	assert.Equal(t, 997.2, odo)

	status, err := v.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusC, status)

	climate, err := v.Climater()
	require.NoError(t, err)
	assert.True(t, climate)

	lat, lon, err := v.Position()
	require.NoError(t, err)
	assert.Equal(t, 52.0907, lat)
	assert.Equal(t, 5.1214, lon)
}

func TestProviderStatus(t *testing.T) {
	for _, tc := range []struct {
		charging string
		want     api.ChargeStatus
	}{
		{`{"plugged": false, "status": "Disconnected"}`, api.StatusA},
		{`{"plugged": true, "status": "Stopped"}`, api.StatusB},
		{`{"plugged": true, "status": "Finished"}`, api.StatusB},
		{`{"plugged": true, "status": "InProgress"}`, api.StatusC},
	} {
		v := provider(t, `{"vehicle": {"energies": [{"type": "Electric", "extension": {"electric": {"charging": `+tc.charging+`}}}]}}`)

		status, err := v.Status()
		require.NoError(t, err)
		assert.Equal(t, tc.want, status, tc.charging)
	}
}

func TestProviderWithoutBattery(t *testing.T) {
	v := provider(t, `{"vehicle": {"energies": [{"type": "Fuel", "level": 48}]}}`)

	_, err := v.Soc()
	assert.ErrorIs(t, err, api.ErrNotAvailable)

	_, _, err = v.Position()
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestTokenUserID(t *testing.T) {
	jwt := func(claims string) string {
		return "x." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".y"
	}

	uid, err := Token{ID: jwt(`{"sub": "account-1"}`)}.UserID()
	require.NoError(t, err)
	assert.Equal(t, "account-1", uid)

	for _, id := range []string{"", "x", jwt(`{}`), jwt(`not json`)} {
		_, err := Token{ID: id}.UserID()
		assert.Error(t, err, id)
	}
}

func TestTokenResponse(t *testing.T) {
	previous := Token{Refresh: "refresh", ID: "id"}

	token, err := tokenResponse{AccessToken: "access", ExpiresIn: 3599}.token(previous)
	require.NoError(t, err)
	assert.Equal(t, "refresh", token.Refresh, "kept if the response has none")
	assert.Equal(t, "id", token.ID)
	assert.True(t, token.Valid())
	assert.WithinDuration(t, time.Now().Add(3599*time.Second), token.Expiry, time.Minute)

	_, err = tokenResponse{}.token(previous)
	assert.Error(t, err)

	assert.False(t, Token{Access: "access", Expiry: time.Now().Add(time.Minute)}.Valid(), "renewed shortly before it expires")
}

func TestBrands(t *testing.T) {
	b, err := LookupBrand("Jeep")
	require.NoError(t, err)
	assert.Equal(t, "sp4je://oauth2redirect/", b.redirectURI())
	assert.Equal(t, "https://jeep.identity.stellantis.com/", b.loginPage())

	_, err = LookupBrand("tesla")
	assert.Error(t, err)
}

func TestUrlEncodeValue(t *testing.T) {
	assert.Equal(t, "aZ09", urlEncodeValue("aZ09"))
	assert.Equal(t, "a+b%2fc%3a%5f", urlEncodeValue("a b/c:_"))
}

func TestFormatOTP(t *testing.T) {
	for _, tc := range []struct {
		v      uint64
		format string
		want   string
	}{
		{0, "8LC", "aaaaaaaa"},
		{1, "8LC", "baaaaaaa"},
		{36, "8LC", "abaaaaaa"},
		{35, "8LC", "9aaaaaaa"},
		{12345, "8C", "00012345"},
		{0x7FFFFF + 1 + 7, "8C", "00000007"},
	} {
		got, err := formatOTP(tc.v, tc.format)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, "%d %s", tc.v, tc.format)
	}

	_, err := formatOTP(1, "6C")
	assert.Error(t, err)
}

func TestSha256Int38(t *testing.T) {
	for _, s := range []string{"", "abc", "k1:42:secret"} {
		d := sha256.Sum256([]byte(s))
		v := binary.BigEndian.Uint64(d[:8])
		want := (((v >> 32) & 0xFFFFFFF) << 10) | (v & 0x3FF)

		assert.Equal(t, want, sha256Int38(s), s)
		assert.Less(t, sha256Int38(s), uint64(1)<<38)
	}
}

func TestAES(t *testing.T) {
	key := "000102030405060708090a0b0c0d0e0f"
	data := "00112233445566778899aabbccddeeff"

	enc, err := aesEncryptHex(data, key)
	require.NoError(t, err)
	assert.NotEqual(t, data, enc)

	dec, err := aesDecryptHex128(enc, key)
	require.NoError(t, err)
	assert.Equal(t, data, dec)

	two, err := aesEncryptHex(data+data, key)
	require.NoError(t, err)
	dec, err = aesDecryptHex128(two, key)
	require.NoError(t, err)
	assert.Equal(t, data, dec, "only the first block")

	_, err = aesEncryptHex("00", key)
	assert.Error(t, err)
}

// rsaKey creates a key with the protocol's exponent 17
func rsaKey(t *testing.T) (n, d *big.Int, size int) {
	t.Helper()

	for {
		p, err := rand.Prime(rand.Reader, 1024)
		require.NoError(t, err)
		q, err := rand.Prime(rand.Reader, 1024)
		require.NoError(t, err)

		phi := new(big.Int).Mul(new(big.Int).Sub(p, big.NewInt(1)), new(big.Int).Sub(q, big.NewInt(1)))
		d = new(big.Int).ModInverse(big.NewInt(rsaExponent), phi)
		if d == nil {
			continue
		}

		n = new(big.Int).Mul(p, q)
		return n, d, (n.BitLen() + 7) / 8
	}
}

func TestOAEPDecodePublic(t *testing.T) {
	n, d, k := rsaKey(t)
	modulus := n.Text(16)

	// the server pads and "encrypts" with its private key
	encode := func(data []byte) string {
		chunk := k - 2*hashLen - 2

		var out []byte
		for i := 0; i < len(data); i += chunk {
			seed := make([]byte, hashLen)
			_, err := rand.Read(seed)
			require.NoError(t, err)

			em := new(big.Int).SetBytes(oaepPad(data[i:min(i+chunk, len(data))], seed, k))
			out = append(out, em.Exp(em, d, n).FillBytes(make([]byte, k))...)
		}

		return hex.EncodeToString(out)
	}

	for _, size := range []int{1, 16, 300} {
		data := make([]byte, size)
		_, err := rand.Read(data)
		require.NoError(t, err)

		got, err := oaepDecodePublic(encode(data), modulus)
		require.NoError(t, err)
		assert.Equal(t, hex.EncodeToString(data), got, "%d bytes", size)
	}

	_, err := oaepDecodePublic("00", modulus)
	assert.Error(t, err)

	// a block that does not decode is refused
	_, err = oaepDecodePublic(hex.EncodeToString(make([]byte, k)), modulus)
	assert.Error(t, err)

	// a modulus from the server that is too small is refused instead of cutting the block
	assert.NotPanics(t, func() {
		_, err = oaepDecodePublic("0000", "c5")
	})
	assert.Error(t, err)
}

func TestInvalidateKeepsRenewedToken(t *testing.T) {
	fresh := Token{Access: "new", Refresh: "refresh", Expiry: time.Now().Add(time.Hour)}

	i := &Identity{token: fresh}
	r := &Remote{state: remoteState{Token: fresh}}

	// a late rejection of the replaced token does not expire the renewed one
	i.Invalidate("old")
	r.invalidate("old")
	assert.True(t, i.token.Valid())
	assert.True(t, r.state.Token.Valid())

	i.Invalidate("new")
	r.invalidate("new")
	assert.False(t, i.token.Valid())
	assert.False(t, r.state.Token.Valid())
	assert.Equal(t, "refresh", r.state.Token.Refresh)
}

func TestIdentityCredentials(t *testing.T) {
	i := &Identity{user: "user", password: "old", failure: ErrLogin, failedAt: time.Now()}

	// the backoff stays for unchanged credentials
	i.setCredentials("user", "old")
	assert.Error(t, i.failure)

	// changed credentials may log in again right away
	i.setCredentials("user", "new")
	assert.NoError(t, i.failure)
	assert.Equal(t, "new", i.password)
}

func TestRemotePinChanged(t *testing.T) {
	soft := SoftTokenState{DeviceID: "device", HostID: "_", Alea: "alea"}
	r := &Remote{pin: "1234", state: remoteState{Soft: soft}}

	// unknown until the soft token was activated through evcc
	assert.False(t, r.pinChanged())

	r.state.PinHash = pinHash("1234", soft)
	assert.False(t, r.pinChanged())

	r.pin = "4321"
	assert.True(t, r.pinChanged())
}

func TestUsableServer(t *testing.T) {
	for server, usable := range map[string]bool{
		"https://otp.mpsa.com":          true,
		"https://OTP2.mpsa.com/path":    true,
		"https://mpsa.com":              true,
		"http://otp.mpsa.com":           false,
		"https://evil.example":          false,
		"https://mpsa.com.evil.example": false,
		"https://evilmpsa.com":          false,
		"https://user@otp.mpsa.com":     false,
		"https://otp.mpsa.com?x=1":      false,
		"":                              false,
	} {
		assert.Equal(t, usable, usableServer(server), server)
	}
}

func TestOAEPEncryptRoundTrip(t *testing.T) {
	// what the client encrypts with the public key can only be read with the private key
	n, d, k := rsaKey(t)

	enc, err := oaepEncrypt([]byte("2580"), n.Text(16))
	require.NoError(t, err)

	raw, err := hex.DecodeString(enc)
	require.NoError(t, err)
	require.Len(t, raw, k)

	c := new(big.Int).SetBytes(raw)
	em := c.Exp(c, d, n).FillBytes(make([]byte, k))

	maskedSeed, maskedDB := em[1:1+hashLen], em[1+hashLen:]
	seed := xorBytes(maskedSeed, mgf1(maskedDB, hashLen))
	db := xorBytes(maskedDB, mgf1(seed, k-hashLen-1))

	assert.Equal(t, lhash[:], db[:hashLen])
	assert.Equal(t, []byte("2580"), db[len(db)-4:])
}

func TestParseResponse(t *testing.T) {
	r, err := parseResponse([]byte(`<ActionSetup><err>OK</err><challenge>abc</challenge><s_id>1</s_id><s_id>2</s_id></ActionSetup>`), "ActionSetup")
	require.NoError(t, err)
	assert.Equal(t, "OK", r.first("err"))
	assert.Equal(t, []string{"1", "2"}, r["s_id"])

	// wrapped in another element
	r, err = parseResponse([]byte(`<root><ActionFinalize><err>NOK:CODE</err></ActionFinalize></root>`), "ActionFinalize")
	require.NoError(t, err)
	assert.Equal(t, "NOK:CODE", r.first("err"))

	// a declared character set is not an obstacle
	r, err = parseResponse([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><ActionSetup><err>OK</err></ActionSetup>`), "ActionSetup")
	require.NoError(t, err)
	assert.Equal(t, "OK", r.first("err"))

	_, err = parseResponse([]byte(`not xml`), "ActionSetup")
	assert.ErrorContains(t, err, "not xml")
}

func TestSoftTokenSerial(t *testing.T) {
	st := SoftTokenState{DeviceID: "dev", HostID: "_", Alea: "alea"}
	assert.Equal(t, "dev/_/alea", st.serial())
	assert.Equal(t, sha256Hex("2580;dev/_/alea")[:32], st.kma("2580"))
	assert.False(t, st.Activated())

	st.ID, st.K1, st.Secrets = "id", "k1", map[string]string{"svc": "secret"}
	assert.True(t, st.Activated())
}

func TestProviderWakeUp(t *testing.T) {
	stale := `{"updatedAt": "2020-01-01T00:00:00Z", "vehicle": {"energies": [{"type": "Electric", "extension": {"electric": {"charging": {"plugged": true, "status": "InProgress"}}}}]}}`

	for _, tc := range []struct {
		name string
		body string
		wake bool
	}{
		{"plugged and stale", stale, true},
		{"finished", strings.Replace(stale, "InProgress", "Finished", 1), false},
		{"not plugged", strings.Replace(stale, `"plugged": true`, `"plugged": false`, 1), false},
		{"fresh", strings.Replace(stale, "2020-01-01T00:00:00Z", time.Now().UTC().Format(time.RFC3339), 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var res Telemetry
			require.NoError(t, json.Unmarshal([]byte(tc.body), &res))

			woken := make(chan struct{}, 2)
			v := &Provider{
				log:      util.NewLogger("test"),
				reset:    func() {},
				expiry:   5 * time.Minute,
				interval: time.Hour,
				wake: func() error {
					woken <- struct{}{}
					return nil
				},
			}

			v.refresh(res)
			v.refresh(res)

			if tc.wake {
				select {
				case <-woken:
				case <-time.After(time.Second):
					t.Fatal("not woken up")
				}
			}

			time.Sleep(50 * time.Millisecond)
			assert.Empty(t, woken, "once per interval")
		})
	}
}

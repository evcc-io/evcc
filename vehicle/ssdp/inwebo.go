package ssdp

import (
	"bytes"
	"crypto/aes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
)

// The inWebo soft token is the second factor that authorizes remote commands.
// It is activated once with a code received by SMS and the PIN. After that it generates
// one-time passwords that are exchanged for the remote command token.
// The protocol is the one of the apps' inWebo library (MAC mode), see
// https://github.com/hass-uconnect/py-stellantis-ssdp (Apache-2.0).
const (
	inweboURL        = "https://otp.mpsa.com"
	inweboDomain     = "mpsa.com"
	inweboMacID      = "bb8e981582b0f31353108fb020bead1c"
	inweboVersion    = "Generator-1.0/0.2.16"
	inweboPath       = "/iwws/MAC"
	inweboLang       = "fr"
	inweboDeviceName = "evcc"
	rsaExponent      = 17
	otpAlphabet      = "abcdefghijklmnopqrstuvwxyz0123456789"
	hashLen          = sha256.Size
)

var lhash = sha256.Sum256(nil)

// ErrRemoteAuth indicates that the soft token or the remote token was refused
var ErrRemoteAuth = errors.New("remote authorization refused")

// SoftTokenState is the persistent state of a soft token. The server counts synchronizations
// and rotates keys, so it has to be saved after every call. A lost state means activating again.
type SoftTokenState struct {
	DeviceID string            `json:"deviceId"`
	HostID   string            `json:"hostId"`
	Alea     string            `json:"alea"`
	ID       string            `json:"id"`
	Server   string            `json:"server"`
	LastSync int               `json:"lastSync"`
	Kfact    string            `json:"kfact"`
	K0       string            `json:"k0"`
	K1       string            `json:"k1"`
	Services []string          `json:"services"`
	Secrets  map[string]string `json:"secrets"`
	Acks     []string          `json:"acks"`
}

// NewSoftTokenState creates the state of a new, not yet activated soft token
func NewSoftTokenState() (SoftTokenState, error) {
	device, err := randomHex(8)
	if err != nil {
		return SoftTokenState{}, err
	}

	return SoftTokenState{DeviceID: device, HostID: "_", Secrets: make(map[string]string)}, nil
}

func (s SoftTokenState) serial() string {
	return fmt.Sprintf("%s/%s/%s", truncate(s.DeviceID, 64), truncate(s.HostID, 64), s.Alea)
}

// Activated reports whether the soft token can generate passwords
func (s SoftTokenState) Activated() bool {
	return s.ID != "" && s.K1 != "" && len(s.Secrets) > 0
}

// kma is the key derived from the PIN and the serial
func (s SoftTokenState) kma(pin string) string {
	return sha256Hex(pin + ";" + s.serial())[:32]
}

func (s SoftTokenState) clone() SoftTokenState {
	c := s
	c.Services = slices.Clone(s.Services)
	c.Acks = slices.Clone(s.Acks)
	c.Secrets = make(map[string]string, len(s.Secrets))
	for k, v := range s.Secrets {
		c.Secrets[k] = v
	}
	return c
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// --- primitives ---

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// urlEncodeValue encodes a query value like the library: alphanumerics are kept, spaces become + and everything else %xx
func urlEncodeValue(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02x", c)
		}
	}
	return b.String()
}

// aesDecryptHex128 decrypts hex data with AES-128-ECB and returns the first 16 bytes as hex
func aesDecryptHex128(dataHex, keyHex string) (string, error) {
	if dataHex == "" {
		return "", nil
	}

	data, err := hex.DecodeString(dataHex)
	if err != nil {
		return "", err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", errors.New("unexpected AES data length")
	}

	out := make([]byte, len(data))
	for i := 0; i < len(data); i += aes.BlockSize {
		block.Decrypt(out[i:], data[i:])
	}

	return hex.EncodeToString(out[:aes.BlockSize]), nil
}

// aesEncryptHex encrypts hex data (whole blocks) with AES-128-ECB
func aesEncryptHex(dataHex, keyHex string) (string, error) {
	if dataHex == "" || len(dataHex)%32 != 0 {
		return "", errors.New("unexpected AES data length")
	}

	data, err := hex.DecodeString(dataHex)
	if err != nil {
		return "", err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	out := make([]byte, len(data))
	for i := 0; i < len(data); i += aes.BlockSize {
		block.Encrypt(out[i:], data[i:])
	}

	return hex.EncodeToString(out), nil
}

func mgf1(seed []byte, length int) []byte {
	var out []byte
	for i := 0; len(out) < length; i++ {
		var counter [4]byte
		binary.BigEndian.PutUint32(counter[:], uint32(i))
		sum := sha256.Sum256(append(slices.Clone(seed), counter[:]...))
		out = append(out, sum[:]...)
	}
	return out[:length]
}

func xorBytes(a, b []byte) []byte {
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i]
	}
	return out
}

func parseModulus(modulusHex string) (*big.Int, int, error) {
	n, ok := new(big.Int).SetString(modulusHex, 16)
	if !ok || n.Sign() <= 0 {
		return nil, 0, errors.New("invalid RSA modulus")
	}

	return n, (n.BitLen() + 7) / 8, nil
}

// oaepPad builds an OAEP block (SHA-256, MGF1-SHA-256) of k bytes
func oaepPad(m, seed []byte, k int) []byte {
	db := slices.Concat(lhash[:], make([]byte, k-len(m)-2*hashLen-2), []byte{1}, m)
	maskedDB := xorBytes(db, mgf1(seed, k-hashLen-1))
	maskedSeed := xorBytes(seed, mgf1(maskedDB, hashLen))
	return slices.Concat([]byte{0}, maskedSeed, maskedDB)
}

// oaepEncrypt RSA-OAEP encrypts data with a public modulus (e=17). Long data is split into blocks like the library does.
func oaepEncrypt(data []byte, modulusHex string) (string, error) {
	n, k, err := parseModulus(modulusHex)
	if err != nil {
		return "", err
	}

	chunk := k - 2*hashLen - 2
	if chunk <= 0 {
		return "", errors.New("RSA modulus too small")
	}

	var out []byte
	for i := 0; i < max(len(data), 1); i += chunk {
		m := data[i:min(i+chunk, len(data))]

		seed := make([]byte, hashLen)
		if _, err := rand.Read(seed); err != nil {
			return "", err
		}

		em := new(big.Int).SetBytes(oaepPad(m, seed, k))
		c := em.Exp(em, big.NewInt(rsaExponent), n)
		out = append(out, c.FillBytes(make([]byte, k))...)
	}

	return hex.EncodeToString(out), nil
}

// oaepDecodePublic decodes data that the server encoded with its private key, using the public modulus
func oaepDecodePublic(dataHex, modulusHex string) (string, error) {
	n, k, err := parseModulus(modulusHex)
	if err != nil {
		return "", err
	}

	// the block needs room for the seed and a hash, the modulus comes from the server
	if k < 2*hashLen+2 {
		return "", errors.New("RSA modulus too small")
	}

	raw, err := hex.DecodeString(dataHex)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || len(raw)%k != 0 {
		return "", errors.New("unexpected RSA block length")
	}

	var out []byte
	for i := 0; i < len(raw); i += k {
		c := new(big.Int).SetBytes(raw[i : i+k])
		if c.Cmp(n) >= 0 {
			return "", errors.New("invalid RSA block")
		}

		em := c.Exp(c, big.NewInt(rsaExponent), n).FillBytes(make([]byte, k))
		maskedSeed, maskedDB := em[1:1+hashLen], em[1+hashLen:]
		seed := xorBytes(maskedSeed, mgf1(maskedDB, hashLen))
		db := xorBytes(maskedDB, mgf1(seed, k-hashLen-1))

		rest := db[hashLen:]
		sep := bytes.IndexByte(rest, 1)
		if em[0] != 0 || !bytes.Equal(db[:hashLen], lhash[:]) || sep < 0 || slices.ContainsFunc(rest[:sep], func(b byte) bool { return b != 0 }) {
			return "", errors.New("OAEP decoding failed")
		}

		out = append(out, rest[sep+1:]...)
	}

	return hex.EncodeToString(out), nil
}

// sha256Int38 is the 38-bit integer the password is derived from
func sha256Int38(s string) uint64 {
	d := sha256.Sum256([]byte(s))
	hi := uint64(binary.BigEndian.Uint32(d[0:4]))
	lo := uint64(binary.BigEndian.Uint32(d[4:8]))
	return ((hi & 0xFFFFFFF) << 10) + (lo & 0x3FF)
}

// formatOTP formats the password: 8LC is 8 base-36 characters (least significant first), 8C 8 decimal digits
func formatOTP(v uint64, format string) (string, error) {
	switch format {
	case "8LC":
		out := make([]byte, 8)
		for i := range out {
			out[i] = otpAlphabet[v%36]
			v /= 36
		}
		return string(out), nil

	case "8C":
		return fmt.Sprintf("%08d", v&0x7FFFFF), nil

	default:
		return "", fmt.Errorf("%w: unsupported password format %q", ErrRemoteAuth, format)
	}
}

// --- protocol ---

type param [2]string

func kv(k, v string) param { return param{k, v} }

// proofs are the hashes that prove the knowledge of the keys
func proofs(s SoftTokenState, challenge, secret string) []param {
	prefix := challenge + ";" + s.K0 + ";"
	return []param{
		kv("R0", sha256Hex(prefix+s.serial())),
		kv("R1", sha256Hex(prefix+s.K1)),
		kv("R2", sha256Hex(prefix+secret)),
	}
}

type xmlNode struct {
	XMLName xml.Name
	Nodes   []xmlNode `xml:",any"`
	Text    string    `xml:",chardata"`
}

type response map[string][]string

func (r response) first(key string) string {
	if v := r[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (r response) int(key string) int {
	n, _ := strconv.Atoi(r.first(key))
	return n
}

func parseResponse(body []byte, action string) (response, error) {
	var root xmlNode

	dec := xml.NewDecoder(bytes.NewReader(body))
	// the values are ascii, whatever character set the response declares
	dec.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }

	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("inWebo %s: invalid XML response: %w (%q)", action, err, truncate(strings.TrimSpace(string(body)), 120))
	}

	if root.XMLName.Local != action {
		for _, n := range root.Nodes {
			if n.XMLName.Local == action {
				root = n
				break
			}
		}
	}

	out := make(response)
	for _, n := range root.Nodes {
		out[n.XMLName.Local] = append(out[n.XMLName.Local], n.Text)
	}

	return out, nil
}

// usableServer reports whether a server address received in a response can be used. The requests carry the same data as
// those to the default server, so it has to be https and a host of the inWebo service.
func usableServer(s string) bool {
	if !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "?#") {
		return false
	}

	u, err := url.Parse(s)
	if err != nil || u.User != nil {
		return false
	}

	host := strings.ToLower(u.Hostname())
	return host == inweboDomain || strings.HasSuffix(host, "."+inweboDomain)
}

// synchro applies the synchronization data of a response to the state
func (s *SoftTokenState) synchro(r response, kma string) error {
	if v := r.first("id"); v != "" {
		s.ID = v
	}
	if v := r.first("server"); usableServer(v) {
		s.Server = v
	}
	if v := r.first("K0"); v != "" {
		k, err := aesDecryptHex128(v, kma)
		if err != nil {
			return err
		}
		s.K0 = k
	}
	if v := r.first("K1"); v != "" {
		k, err := aesDecryptHex128(v, kma)
		if err != nil {
			return err
		}
		s.K1 = k
	}
	if v := r.first("dK1"); v != "" {
		s.K1 = sha256Hex(s.K1 + ";" + v)[:32]
	}
	if r.first("s_n") != "" {
		s.LastSync = r.int("Tsync")
		ids := r["s_id"]
		s.Services = slices.Clone(ids[:min(r.int("s_n"), len(ids))])
	}
	if r.first("m_n") != "" {
		s.Acks = nil
		flags := r["m_ack"]
		for i, id := range r["m_id"] {
			if i < len(flags) && flags[i] == "2" {
				s.Acks = append(s.Acks, id)
			}
		}
	}

	return nil
}

// SoftToken is an inWebo soft token with its state
type SoftToken struct {
	client *http.Client
	State  SoftTokenState
}

// NewSoftToken creates a soft token client for the state
func NewSoftToken(log *util.Logger, state SoftTokenState) *SoftToken {
	client := request.NewClient(log)
	// a redirect could send the codes and proofs to a plain http address
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return &SoftToken{client: client, State: state}
}

func (s *SoftToken) call(action, mode string, params []param) (response, error) {
	base := inweboURL
	if usableServer(s.State.Server) {
		base = s.State.Server
	}

	var q strings.Builder
	for i, p := range slices.Concat([]param{kv("action", action), kv("mode", mode)}, params) {
		if i > 0 {
			q.WriteByte('&')
		}
		q.WriteString(p[0] + "=" + urlEncodeValue(p[1]))
	}

	req, err := http.NewRequest(http.MethodGet, base+inweboPath+"?"+q.String(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("inWebo %s/%s: HTTP %d", action, mode, resp.StatusCode)
	}

	r, err := parseResponse(body, action)
	if err != nil {
		return nil, err
	}

	if e := r.first("err"); e != "OK" {
		if e == "" {
			e = "no status"
		}
		return nil, fmt.Errorf("%w: inWebo %s/%s: %s", ErrRemoteAuth, action, mode, e)
	}

	return r, nil
}

func (s *SoftToken) common() []param {
	return []param{
		kv("id", s.State.ID),
		kv("macid", inweboMacID),
		kv("lastsync", strconv.Itoa(s.State.LastSync)),
	}
}

func (s *SoftToken) setup(mode string, params ...param) (response, error) {
	r, err := s.call("ActionSetup", mode, slices.Concat(s.common(), []param{kv("version", inweboVersion)}, params))
	if err != nil {
		return nil, err
	}

	if v := r.first("Kfact"); v != "" {
		s.State.Kfact = v
	}

	return r, nil
}

func (s *SoftToken) finalize(mode, challenge, secret string, params ...param) (response, error) {
	var ack strings.Builder
	for _, a := range s.State.Acks {
		ack.WriteString(a + ":")
	}

	return s.call("ActionFinalize", mode, slices.Concat(
		s.common(),
		[]param{kv("version", inweboVersion), kv("lang", inweboLang)},
		proofs(s.State, challenge, secret),
		[]param{kv("ack", ack.String())},
		params,
	))
}

// Activate activates the soft token with the code received by SMS and the PIN.
// On failure the state is left as it was.
func (s *SoftToken) Activate(code, pin string) error {
	if code == "" || pin == "" {
		return errors.New("activation code and PIN are required")
	}

	backup := s.State.clone()
	s.State = SoftTokenState{DeviceID: backup.DeviceID, HostID: backup.HostID, Secrets: make(map[string]string)}

	if err := s.activate(code, pin); err != nil {
		s.State = backup
		return err
	}

	if !s.State.Activated() {
		s.State = backup
		return fmt.Errorf("%w: inWebo activation did not complete (no service secret)", ErrRemoteAuth)
	}

	return nil
}

func (s *SoftToken) activate(code, pin string) error {
	st := &s.State

	r, err := s.setup("activate", kv("code", code))
	if err != nil {
		return err
	}

	challenge := r.first("challenge")
	if st.Kfact == "" || r.first("Kiw") == "" {
		return fmt.Errorf("%w: inWebo activation: no server key", ErrRemoteAuth)
	}

	kiw, err := oaepDecodePublic(r.first("Kiw"), st.Kfact)
	if err != nil {
		return err
	}

	if st.Alea, err = randomHex(16); err != nil {
		return err
	}

	kma := st.kma(pin)
	kmaBytes, err := hex.DecodeString(kma)
	if err != nil {
		return err
	}

	encKma, err := oaepEncrypt(kmaBytes, kiw)
	if err != nil {
		return err
	}
	encPin, err := oaepEncrypt([]byte(pin), kiw)
	if err != nil {
		return err
	}

	r, err = s.finalize("activate", challenge, "",
		kv("serial", st.serial()),
		kv("code", code),
		kv("Kma", encKma),
		kv("pin", encPin),
		kv("name", inweboDeviceName),
	)
	if err != nil {
		return err
	}

	if err := st.synchro(r, kma); err != nil {
		return err
	}

	count := r.int("ms_n")
	if count <= 0 {
		return nil
	}

	// secure the services with random secrets
	challenge = r.first("challenge")
	ids, keys := r["ms_id"], r["ms_key"]
	if len(ids) < count || len(keys) < count {
		return fmt.Errorf("%w: inWebo activation: incomplete service list", ErrRemoteAuth)
	}

	params := []param{kv("ms_n", strconv.Itoa(count))}
	for i := range count {
		secret, err := randomHex(16)
		if err != nil {
			return err
		}

		serviceKey, err := oaepDecodePublic(keys[i], st.Kfact)
		if err != nil {
			return err
		}

		if st.Secrets[ids[i]], err = aesEncryptHex(secret, kma); err != nil {
			return err
		}

		secretBytes, err := hex.DecodeString(secret)
		if err != nil {
			return err
		}
		enc, err := oaepEncrypt(secretBytes, serviceKey)
		if err != nil {
			return err
		}

		params = append(params, kv(fmt.Sprintf("ms_id%d", i), ids[i]), kv(fmt.Sprintf("ms_val%d", i), enc))
	}

	r, err = s.call("ActionFinalize", "ms", slices.Concat(s.common(), proofs(*st, challenge, pin), params))
	if err != nil {
		return err
	}

	return st.synchro(r, kma)
}

func (s *SoftToken) service() (string, error) {
	for _, id := range s.State.Services {
		if _, ok := s.State.Secrets[id]; ok {
			return id, nil
		}
	}

	for id := range s.State.Secrets {
		return id, nil
	}

	return "", fmt.Errorf("%w: the soft token is not activated", ErrRemoteAuth)
}

// OTP generates a one-time password. The state changes even if this fails after the first request, so it has to be persisted in any case.
func (s *SoftToken) OTP(pin string) (string, error) {
	if !s.State.Activated() {
		return "", fmt.Errorf("%w: the soft token is not activated", ErrRemoteAuth)
	}

	st := &s.State
	sid, err := s.service()
	if err != nil {
		return "", err
	}
	kma := st.kma(pin)

	r, err := s.setup("otp", kv("sid", sid))
	if err != nil {
		return "", err
	}

	r, err = s.finalize("otp", r.first("challenge"), pin, kv("sid", sid), kv("keytype", "0"))
	if err != nil {
		return "", err
	}

	if err := st.synchro(r, kma); err != nil {
		return "", err
	}

	defi := r.int("defi")
	secret := st.Secrets[sid]
	if defi > 0 {
		if secret, err = aesDecryptHex128(secret, kma); err != nil {
			return "", err
		}
	}

	return formatOTP(sha256Int38(fmt.Sprintf("%s:%d:%s", st.K1, defi, secret)), r.first("format"))
}

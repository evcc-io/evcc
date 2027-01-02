package templates

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"dario.cat/mergo"
	"github.com/gosimple/slug"
	"github.com/spf13/cast"
)

const (
	ParamUsage  = "usage"
	ParamModbus = "modbus"

	HemsTypeSMA = "sma"

	inheritPrefix = "..." // text prefix, appends to the inherited text instead of replacing it

	ModbusChoiceRS485    = "rs485"
	ModbusChoiceTCPIP    = "tcpip"
	ModbusChoiceUDP      = "udp"
	ModbusChoiceUDPMBAP  = "udpmbap"
	ModbusKeyRS485Serial = "rs485serial"
	ModbusKeyRS485TCPIP  = "rs485tcpip"
	ModbusKeyTCPIP       = "tcpip"
	ModbusKeyUDP         = "udp"
	ModbusKeyUDPMBAP     = "udpmbap"

	ModbusParamId         = "id"
	ModbusParamDevice     = "device"
	ModbusParamBaudrate   = "baudrate"
	ModbusParamComset     = "comset"
	ModbusParamURI        = "uri"
	ModbusParamHost       = "host"
	ModbusParamPort       = "port"
	ModbusParamRTU        = "rtu"
	ModbusParamTLS        = "tls"
	ModbusParamInsecure   = "insecure"
	ModbusParamClientCert = "clientcert"
	ModbusParamClientKey  = "clientkey"
	ModbusParamDelay      = "delay"
	ModbusParamTimeout    = "timeout"
)

const (
	RenderModeDocs int = iota
	RenderModeUnitTest
	RenderModeInstance
)

var (
	ValidModbusChoices = []string{ModbusChoiceRS485, ModbusChoiceTCPIP, ModbusChoiceUDP, ModbusChoiceUDPMBAP}

	// ModbusParams contains all field names used by modbus templates
	ModbusParams = []string{
		ModbusParamId, ModbusParamDevice, ModbusParamBaudrate, ModbusParamComset,
		ModbusParamURI, ModbusParamHost, ModbusParamPort, ModbusParamRTU,
		ModbusParamTLS, ModbusParamInsecure, ModbusParamClientCert, ModbusParamClientKey,
		ModbusParamDelay, ModbusParamTimeout,
	}

	ModbusConnectionTypes = []string{
		ModbusKeyTCPIP, ModbusKeyUDP, ModbusKeyUDPMBAP, ModbusKeyRS485Serial, ModbusKeyRS485TCPIP,
	}
)

const (
	RequirementSponsorship  = "sponsorship"  // Sponsorship is required
	RequirementSkipTest     = "skiptest"     // Template should be rendered but not tested
	RequirementRemoteAccess = "remoteaccess" // Remote access must be enabled, e.g. for public callback endpoints
)

var ValidRequirements = []string{RequirementSponsorship, RequirementSkipTest, RequirementRemoteAccess}

var predefinedTemplateProperties = slices.Concat(
	[]string{"type", "template", "name"}, ModbusParams, ModbusConnectionTypes,
)

// Pattern contains regex pattern and examples for input validation
type Pattern struct {
	Regex    string   `json:",omitempty"`
	Examples []string `json:",omitempty"`
}

// Validate checks if a value matches the pattern and returns a descriptive error if not
func (p *Pattern) Validate(value string) error {
	if p.Regex == "" {
		return nil
	}

	matched, err := regexp.MatchString(p.Regex, value)
	if err != nil {
		return fmt.Errorf("invalid regex pattern: %w", err)
	}
	if matched {
		return nil
	}

	errMsg := fmt.Sprintf("value %q does not match required pattern", value)
	if len(p.Examples) > 0 {
		errMsg += fmt.Sprintf(". Valid examples: %s", strings.Join(p.Examples, ", "))
	}
	return errors.New(errMsg)
}

// TextLanguage contains language-specific texts
type TextLanguage struct {
	Generic string `json:",omitempty"` // language independent
	DE      string `json:",omitempty"` // german text
	EN      string `json:",omitempty"` // english text
}

func (t *TextLanguage) String(lang string) string {
	switch {
	case lang == "de" && t.DE != "":
		return t.DE
	case lang == "en" && t.EN != "":
		return t.EN
	default:
		if t.Generic != "" {
			return t.Generic
		}
		return t.DE
	}
}

// ShortString reduces help texts to one line and adds ...
func (t *TextLanguage) ShortString(lang string) string {
	help := t.String(lang)
	scanner := bufio.NewScanner(strings.NewReader(help))

	var short string
	for scanner.Scan() {
		if short == "" {
			short = scanner.Text()
		} else {
			short += "..."
			break
		}
	}

	return short
}

// Update the language specific texts
//
// always true to always update if the new value is not empty
//
// always false to update only if the old value is empty and the new value is not empty
func (t *TextLanguage) Update(new TextLanguage, always bool) {
	if (new.Generic != "" && always) || (!always && t.Generic == "" && new.Generic != "") {
		t.Generic = new.Generic
	}
	if (new.DE != "" && always) || (!always && t.DE == "" && new.DE != "") {
		t.DE = new.DE
	}
	if (new.EN != "" && always) || (!always && t.EN == "" && new.EN != "") {
		t.EN = new.EN
	}
}

// MarshalJSON implements the json.Marshaler interface
func (t TextLanguage) MarshalJSON() ([]byte, error) {
	mu.Lock()
	defer mu.Unlock()
	return json.Marshal(t.String(encoderLanguage))
}

func (r Requirements) MarshalJSON() ([]byte, error) {
	mu.Lock()
	custom := struct {
		EVCC        []string `json:",omitempty"`
		Description string   `json:",omitempty"`
	}{
		EVCC:        r.EVCC,
		Description: r.Description.String(encoderLanguage),
	}
	mu.Unlock()
	return json.Marshal(custom)
}

// Requirements
type Requirements struct {
	EVCC        []string     // EVCC requirements, e.g. sponsorship
	Description TextLanguage // Description of requirements, e.g. how the device needs to be prepared
}

// Caveat documents a known device limitation
type Caveat struct {
	Description TextLanguage // localized description of the limitation
	Link        string       `json:",omitempty"` // optional URL with more details
}

func (c Caveat) MarshalJSON() ([]byte, error) {
	mu.Lock()
	custom := struct {
		Description string `json:",omitempty"`
		Link        string `json:",omitempty"`
	}{
		Description: c.Description.String(encoderLanguage),
		Link:        c.Link,
	}
	mu.Unlock()
	return json.Marshal(custom)
}

// Param is a proxy template parameter
// Params can be defined:
// 1. in the template: uses entries in 4. for default properties and values, can be overwritten here
// 2. in defaults.yaml presets: can ne referenced in 1 and some values set here can be overwritten in 1. See OverwriteProperties method
// 3. in defaults.yaml modbus section: are referenced in 1 by a `name:modbus` param entry. Some values here can be overwritten in 1.
// 4. in defaults.yaml param section: defaults for some params
// 5. in defaults.yaml param section with name suffix, e.g. `maxchargepower+set`: overrides some properties of 4. when referenced by that name in 1. or 2.
// Generelle Reihenfolge der Werte (außer Description, Default, Type):
// 1. defaults.yaml param section
// 2. defaults.yaml presets
// 3. defaults.yaml modbus section
// 4. template
type Param struct {
	Name        string       // Param name which is used for assigning defaults properties and referencing in render
	Description TextLanguage // language specific titles (presented in UI instead of Name)
	Help        TextLanguage // cli configuration help
	Preset      string       `json:"-"`          // Reference a predefined set of params
	Required    bool         `json:",omitempty"` // cli if the user has to provide a non empty value
	Mask        bool         `json:",omitempty"` // cli if the value should be masked, e.g. for passwords
	Private     bool         `json:",omitempty"` // value should be redacted in bug reports, e.g. email, locations, ...
	Advanced    bool         `json:",omitempty"` // cli if the user does not need to be asked. Requires a "Default" to be defined.
	Deprecated  bool         `json:",omitempty"` // if the parameter is deprecated and thus should not be presented in the cli or docs
	Readonly    bool         `json:",omitempty"` // display-only service value for copying, never part of the config
	Default     string       `json:",omitempty"` // default value if no user value is provided in the configuration
	Example     string       `json:",omitempty"` // cli example value
	Value       string       `json:"-"`          // user provided value via cli configuration
	Values      []string     `json:",omitempty"` // user provided list of values e.g. for Type "list"
	Unit        string       `json:",omitempty"` // unit of the value, e.g. "kW", "kWh", "A", "V"
	Usages      []string     `json:",omitempty"` // restrict param to these usage types, e.g. "battery" for home battery capacity
	Type        ParamType    // string representation of the value type, "string" is default
	Choice      []string     `json:",omitempty"` // defines a set of choices, e.g. "grid", "pv", "battery", "charge" for "usage"
	Class       string       `json:",omitempty"` // device class for Type "device", e.g. "charger"
	Usage       string       `json:",omitempty"` // usage context the referenced device is configured for, e.g. "switch"
	Service     string       `json:",omitempty"` // defines a service to provide choices
	Fallback    bool         `json:",omitempty"` // an empty value is read from the device at runtime, the service provides the same value
	Pattern     *Pattern     `json:",omitempty"` // regex pattern and examples for input validation

	// plugin config reading an empty value from the device, set by a `default` mapping
	DefaultFrom map[string]any `yaml:"-" json:"-"`
	Requires    []string       `yaml:"-" json:",omitempty"` // required params DefaultFrom depends on, set when loading the template

	// TODO move somewhere else should not be part of the param definition
	Baudrate int    `json:",omitempty"` // device specific default for modbus RS485 baudrate
	Comset   string `json:",omitempty"` // device specific default for modbus RS485 comset
	Port     int    `json:",omitempty"` // device specific default for modbus TCPIP port
	ID       int    `json:",omitempty"` // device specific default for modbus ID
	Delay    string `json:",omitempty"` // device specific default for modbus delay
	Timeout  string `json:",omitempty"` // device specific default for modbus timeout
}

// DefaultValue returns a default or example value depending on the renderMode
func (p *Param) DefaultValue(renderMode int) any {
	// return empty list to allow iterating over in template
	if p.Type == TypeList {
		if renderMode == RenderModeUnitTest && p.Example != "" {
			return []string{p.Example}
		}
		return []string{}
	}
	if p.Type == TypeZones {
		return []any{}
	}

	if (renderMode == RenderModeDocs || renderMode == RenderModeUnitTest) && p.Default == "" {
		return p.Example
	}

	return p.Default
}

// inherit replaces a leading `...` by the inherited text
func (t *TextLanguage) inherit(from TextLanguage) {
	replace := func(text *string, from string) {
		if rest, ok := strings.CutPrefix(*text, inheritPrefix); ok && from != "" {
			*text = from + rest
		}
	}

	replace(&t.Generic, from.Generic)
	replace(&t.DE, from.DE)
	replace(&t.EN, from.EN)
}

// OverwriteProperties merges properties from parameter definition
func (p *Param) OverwriteProperties(withParam Param) {
	p.Description.inherit(withParam.Description)
	p.Help.inherit(withParam.Help)

	// an inherited default like maxsoc 100 would count as configured and prevent reading the device
	if p.DefaultFrom != nil && withParam.Default != "" {
		withParam.Default = "0"
	}

	if err := mergo.Merge(p, &withParam); err != nil {
		panic(err)
	}
}

func (p *Param) IsAdvanced() bool {
	return p.Advanced && !p.Required
}

func (p *Param) IsMasked() bool {
	return p.Mask
}

func (p *Param) IsPrivate() bool {
	return p.Private
}

func (p *Param) IsRequired() bool {
	return p.Required && !p.Deprecated
}

func (p *Param) IsDeprecated() bool {
	return p.Deprecated
}

func (p *Param) IsZero(s string) bool {
	isAzDec := p.Name == "az" || p.Name == "dec"
	switch p.Type {
	case TypeInt:
		if isAzDec {
			return len(s) == 0
		}
		return cast.ToInt64(s) == 0
	case TypeFloat:
		if isAzDec {
			return len(s) == 0
		}
		return cast.ToFloat64(s) == 0
	case TypeDuration:
		return cast.ToDuration(s) == 0
	default:
		return len(s) == 0
	}
}

// yamlQuote quotes strings for yaml if they would otherwise by modified by the unmarshaler
// validateType checks that the value of a numeric param is a number
func (p *Param) validateType(value string) error {
	var err error
	switch p.Type {
	case TypeInt:
		_, err = cast.ToInt64E(value)
	case TypeFloat:
		_, err = cast.ToFloat64E(value)
	}
	if err != nil {
		return fmt.Errorf("%s is not a valid %s", value, strings.ToLower(p.Type.String()))
	}
	return nil
}

func (p *Param) yamlQuote(value string) string {
	if p.Type != TypeString {
		return value
	}

	return yamlQuote(value)
}

var _ json.Marshaler = (*Param)(nil)

func (p Param) MarshalJSON() ([]byte, error) {
	type param Param
	pp := (param)(p)
	pp.Required = p.IsRequired()
	pp.Advanced = p.IsAdvanced()
	return json.Marshal(pp)
}

// Product contains naming information about a product a template supports
type Product struct {
	Brand        string       // product brand
	Description  TextLanguage // product name
	Capabilities []Capability `json:",omitempty"` // appended to template-level capabilities
	Caveats      []Caveat     `json:",omitempty"` // appended to template-level caveats
	Link         string       `json:",omitempty"` // integration provider link, overrides template-level link
}

// Title returns the product title in the given language
func (p Product) Title(lang string) string {
	return strings.TrimSpace(fmt.Sprintf("%s %s", p.Brand, p.Description.String(lang)))
}

// Identifier returns a unique language-independent identifier for the product
func (p Product) Identifier() string {
	return slug.Make(p.Title("en"))
}

type CountryCode string

func (c CountryCode) IsValid() bool {
	// ensure ISO 3166-1 alpha-2 format
	validCode := regexp.MustCompile(`^[A-Z]{2}$`)
	return validCode.MatchString(string(c))
}

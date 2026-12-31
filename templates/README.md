# Templates folder documentation

## Folders

- definition: hold all device templates definitions in yaml files
  - charger: all charger templates
  - meter: all meter templates
  - vehicle: all vehicle templates
- docs: content is generated via `go generate ./...` using the above templates for the evcc documentation page to be used

## Template Documentation

The following describes each possible element in a yaml file

## `template`

`template` expects a unique template name for the current device class (charger, meter, vehicle are device classes)

## `products`

`products` expects a list of products that work with this template.

Each product contains:

- `brand`: company that makes the product or offers the service. No regions, variants, or API names — those, if required for clarity, belong in `description`.
- `description`: product, service, model, or API name. Expects `generic`, `de`, `en`.

Either `brand` or `description` needs to be set. Examples by device class:

- Vehicles — `brand` is the make, `description` the connected service:
  - `brand: Hyundai`, `description.generic: Bluelink`
  - `brand: Hyundai`, `description.generic: Bluelink (US)`
- Chargers — `brand` is the manufacturer, `description` the product model:
  - `brand: ABL`, `description.generic: eMH1`
  - `brand: ABL`, `description.generic: eMH2`
  - `brand: Alfen`, `description.generic: Eve`
- Meters — `brand` is the manufacturer, `description` the product model:
  - `brand: ABB`, `description.generic: A43`
  - `brand: my-PV`, `description.generic: AC ELWA 2`
- Tariffs — `brand` is the service provider, `description` the API variant:
  - `brand: Electricity Maps`, `description.generic: Commercial API`
  - `brand: Electricity Maps`, `description.generic: Free API`
- Generic integrations (OSS tools, community projects): omit `brand`, put the project name in `description.generic`, set `group: generic`. Keep upstream casing (e.g. `TeslaFi`, `ioBroker.bmw`, `mg2mqtt`).

Note: The official website of the manufacturer or service provider is the reference for the exact spelling.

## `link`

`link` is an optional URL pointing to the integration provider. It is shown during configuration and in the documentation.

Guidelines:

- The URL must start with `https://`.
- Only add a link if it is useful for configuring the device, e.g. the cloud portal where credentials or tokens are managed, the page of the connected service, or the project page of a generic integration.
- Link the page that describes the actual service being integrated, e.g. the dynamic tariff product page or the dataset page, not the company homepage. The homepage is fine when the whole site is that single service.
- Write for end users: the page should describe the service and ideally offer a signup or account/token call to action. Do not link API documentation or developer portals.
- Do not link general product detail or marketing pages, e.g. the manufacturer page of a charger.
- Use canonical, stable URLs in the provider's default language and without tracking parameters. Verify that the URL is live.
- `link` can be set at the template level (applies to all products) and overridden per product via a `link` entry under `products`.

**Example** (template-level link, overridden by a rebranded product):

```yaml
template: smartcharge
link: https://portal.smartcharge.example.com
products:
  - ...
  - brand: PowerCloud
    link: https://portal.powercloud.example.com
```

## `group`

`group` is used to group switchable sockets and generic device support (e.g. SunSpec) templates.

## `protocols`

`protocols` lists how evcc communicates with the device or service, main protocol first. It is mandatory for every non-deprecated template, loading fails otherwise. Templates added via the `--template` flag are exempt.

**Possible values**:

- `modbus`: Modbus TCP, RTU, SunSpec
- `http`: REST or other HTTP API
- `websocket`: WebSocket API
- `mqtt`: MQTT via broker
- `ocpp`: OCPP, the device connects to evcc
- `eebus`: EEBus
- `other`: any other protocol, e.g. vendor TCP or UDP protocols (SMA Speedwire, E3/DC RSCP, Solarman), DSMR, SMTP

**Rules**:

- Templates without any communication (e.g. demo devices, fixed tariffs) declare an empty list: `protocols: []`. Omitting the key is an error.
- If an integration uses several protocols, list all of them and put the one that carries the main data first.
- A protocol wrapped in another one is tagged by the outer protocol only. Example: Modbus frames inside Solarman are `other`.

**Example**:

```yaml
template: go-e-v3
protocols: [http]
```

```yaml
template: tinkerforge-warp-ws
protocols: [websocket, http] # state via WebSocket, commands via HTTP
```

## `cloud`

`cloud: true` marks templates where evcc opens a connection to a vendor or third-party service on the internet and does not work without it. The default configuration and typical usage count, not what is technically possible. The default is `false`.

**Cloud**:

- Vendor APIs: `easee`, `zaptec`, `viessmann`, most vehicles
- Online data: dynamic tariffs, solar and CO2 forecasts
- Vendor MQTT brokers: `cardata`, `zendure-hyper`
- Messaging: `telegram`, `pushover`, `email`. Also `ntfy`, which defaults to the public `ntfy.sh` although it can be self-hosted
- Local device that additionally needs the vendor cloud: `tesla-powerwall-fleet`

**Not cloud**:

- Devices reached in the local network, whatever the protocol
- OCPP: the charger connects to evcc, evcc opens no outbound connection
- Local bridges that talk to a cloud themselves: `teslamate`, `homeassistant`, `mg2mqtt`
- Cloud account needed for setup only: `tuya` (one-time local key retrieval)

**Example**:

```yaml
template: easee
protocols: [websocket, http]
cloud: true
```

## `capabilities`

`capabilities` provides an option to define special capabilities of the device as a list of strings.

**Possible values**:

- `iso151182`: The device supports communicating via ISO 15118-2.
- `mA`: The device supports granular (milliamp) current control.
- `rfid`: The device supports RFID.
- `1p3p`: The device supports 1P/3P phase switching.
- `battery-control`: The device supports battery control.
- `meter`: The device has a built-in energy meter.
- `dim`: The device supports EnWG §14a dimming.
- `curtail`: The device supports EEG §9 curtailment.

`capabilities` can be set at two levels:

- **Template level** (next to `template`): applies to every product.
- **Product level** (under a `products` entry): applies to that product only.

Both levels are merged, not overwritten: template-level capabilities are appended to each product's own list. A product cannot remove an inherited capability, and duplicates are rejected, so do not repeat a template-level capability on a product.

**Example** (all products get `1p3p`; only the second product additionally gets `meter`):

```yaml
template: demo-charger
capabilities: ["1p3p"]
products:
  - brand: Demo
    description:
      generic: Basic
  - brand: Demo
    description:
      generic: Plus
    capabilities: ["meter"] # effective: ["meter", "1p3p"]
```

## `requirements`

`requirements` provides an option to define various requirements / dependencies that need to be setup

### `evcc`

`evcc` is a list of evcc specific system requirements

**Possible Values**:

- `sponsorship`: If the device requires a sponsorship token
- `remoteaccess`: If the device needs this instance publicly reachable over https, e.g. for an OAuth callback or a file the vendor fetches. Shows a hint linking to the remote access setup, saving is not blocked
- `eebus`: If the device is accessed via the EEBus protocol and thus requires the corresponding setup
- `mqtt`: If the device a MQTT setup

### `description`

`description` expects language-specific texts via `de`, `en` to provide specific things the user has to do, e.g. minimum firmware versions or specific hardware setup requirements.

**Markdown formatting**:

- The content can be multiline
- The content supports Markdown formatting
- External URLs should always use Markdown link format with the hostname as display text: `[docs.example.com](https://docs.example.com/path/to/page)`. This provides clear context while keeping the text readable.
- Omit `www.` from the display text: `[example.com](https://www.example.com/path)`
- GitHub URLs use `github.com/user/repo` as display text: `[github.com/user/repo](https://github.com/user/repo)`
- Use code formatting `` `text` `` for technical identifiers, tokens, configuration values, and entity patterns
- Placeholder and example URLs (IP addresses, hostnames, device endpoints) should also use code formatting: `` `http://<charger-host>:8000/semp` ``, `` `ws://<evcc-host>:8887/` ``
- Use angle-bracket placeholders for device addresses: `<evcc-host>`, `<charger-host>`, `<meter-host>`, `<inverter-host>`
- Use only plain ASCII quotes (`”`, `’`) — never typographic/curly quotes (`”`, `”`, `„`, `’`, `’`)
- Use bold formatting `**text**` sparingly and only for important warnings or critical information

Example:

```
en: |
  Requires `hcaptcha` token from [developer.example.com](https://developer.example.com/tokens).
  Configure the SEMP base URL (`http://<charger-host>:8000/semp`).
  Set the backend URL to `ws://<evcc-host>:8887/`.

  **Attention**: Token is only valid for 2 minutes.
```

## `caveats`

`caveats` documents known limitations or unreliable behaviour of a device that otherwise works. This is distinct from `requirements.description`, which covers setup steps the user must perform.

It is a list, so a device can have multiple caveats. Each entry has a language-specific `description` (`de`, `en`) and a `link`.

Like `capabilities`, `caveats` can be set at template level (applies to every product) or product level (under a `products` entry, applies to that product only). Template-level caveats are appended to each product's own list, so do not repeat a template-level caveat on a product.

Guidelines:

- Add **one entry per distinct problem** (e.g. "unreliable meter" and "occasional reboots" are two entries); don't list the same problem twice.
- Keep descriptions **as concise as possible** while still understandable.
- Use **factual wording** describing the observed behaviour.
- Always add a `link` to the single issue or discussion that best documents the problem, so the situation can be re-verified later. It is technically optional, but omitting it should be a rare exception.
- The `description` follows the same Markdown formatting rules as `requirements.description` above.

Example:

```yaml
caveats:
  - description:
      de: Phasenumschaltung deaktiviert sich gelegentlich von selbst.
      en: Phase switching occasionally disables itself.
    link: https://github.com/evcc-io/evcc/issues/21708
```

**Example** (caveat for one product only):

```yaml
template: demo-charger
products:
  - brand: Demo
    description:
      generic: Basic
  - brand: Demo
    description:
      generic: Plus
    caveats:
      - description:
          de: Phasenumschaltung deaktiviert sich gelegentlich von selbst.
          en: Phase switching occasionally disables itself.
        link: https://github.com/evcc-io/evcc/issues/21708
```

## `discovery`

`discovery` describes how the devices of a template can be recognized in the local network. The host suggestions mark matching hosts and use them for auto-fill. Any single hit is a match.

```yaml
discovery:
  mdns: ["_shelly._tcp", "_http._tcp:shelly*"] # service type in the announced spelling, optional instance name pattern after the colon
  hostname: ["shelly*"] # pattern for any DNS or mDNS name of the host, domain is ignored, case-insensitive
  mac: ["8400EC"] # hardware address prefix, 6 to 9 upper case hex digits
```

Guidelines:

- Only add hints verified against the IEEE registry (`mac`), the vendor's documentation, or a real device. A registered prefix does not guarantee that the devices use it, many products contain third-party network modules.
- Hostname patterns must be specific to the vendor. Patterns like `hs*` match unrelated devices.
- ESP-based devices (Shelly, Tasmota, OpenDTU) share the Espressif prefixes. Use `mdns` or `hostname` for them.
- The "Network discovery" modal on the config page (experimental) shows how configured devices appear in the network and is the source for new hints.

## `auth`

`auth` defines OAuth authentication configuration for devices that require user authorization. When specified, the UI OAuth flow and token management are handled automatically. The auth endpoint is called when all required parameters are filled and is re-called on every parameter change.

### `type`

`type` specifies the OAuth provider type. This must reference a dedicated OAuth implementation.

**Available types**: `homeassistant`, `ford-connect`, `viessmann`, `cardata`, `volvo-connected`, `tesla`

### `params`

`params` is a list of parameter names (from the `params` section) that are required for the OAuth configuration. These parameters will be passed to the authentication provider when initiating the OAuth flow. Once all listed parameters have values, the authorization is prepared and the UI displays a redirect link to the external service and device code (if applicable). The preparation is re-triggered whenever any parameter value changes.

**Example**:

```yaml
auth:
  type: viessmann
  params: [clientid, redirecturi, gateway_serial]
```

## `params`

`params` describes the set of parameters the user needs to provide a value for.

## `preset`

`preset` reference value of a predefined params set defined in `parambaselist.yaml`, so these params don't need to be redefined in each template. The `example` and `default` values for each predefined value can be overwritten.

### `name`

`name` expects a name for the parameter, which will be used in the `render` section to reference the param and provide the user entered value.

**Note**: There a few default `name` values with specific internal meaning and consequences!

**Predefined name values**:

- `usage`: specifies a list of meter classes, the device can be used for. Possible values are `grid`, `pv`, `battery`, and `charger`
- `modbus`: specifies that this device is accessed via modbus. It requires the `choice` property to have a list of possible interface values the device provides. These values can be `rs485` and `tcpip`. The command will use either to ask the appropriate questions and settings. The `render` section needs to include the string `{{include "modbus" .}}` in all places where the configuration needs modbus settings.

#### Modbus Options

- `id`: Device specific default for modbus ID
- `port`: Device specific default for modbus TCPIP port
- `baudrate`: Device specific default for modbus RS485 baudrate
- `comset`: Device specific default for modbus RS485 comset

### `description`

`description` allows to define user friendly and language specific names via `de`, `en`, `generic`

### `dependencies`

`dependencies` allows to define a list of checks, when this param should be presented to the user, if it should be only in special cases

#### `name`

`name` referenced the `param` `name` value

#### `check`

`check` defines which kind of check should be performed

**Possible values**:

- `empty`: if the `value` of the referenced `param` `name` should be empty
- `notempty`: if the `value` of the referenced `param` `name` should be **NOT** empty
- `equal`: if the `value` of the referenced `param` `name` should match the value of the `value` property

#### `value`

`value` property is used in the `equal` `check`

### `required`

`required: true` defines if the user has to provide a value. Default is `false`

### `mask`

`mask: true` defines if the user input should be masked in the UI (password field). Used for sensitive credentials like passwords, tokens, and API keys that should be hidden from view. Default is `false`.

**Note**: Cannot be used together with `private`.

### `private`

`private: true` marks a parameter as containing personal data (e.g., email addresses, VIN numbers, MAC addresses, locations). This data will be redacted from bug reports and diagnostic information but is visible in the UI. Default is `false`.

**Examples of private data**: usernames, email addresses, VIN, URI, MAC addresses, latitude/longitude, serial numbers

**Note**: Cannot be used together with `mask`.

### `default`

`default` defines a default value to be used, which will be pre-filled in the configuration UI.

### `example`

`example` provides an example value, so the user can get an idea of what is expected and what to look out for

### `type`

`type` allows to define the value type to let the UI verify the user provided content

**Possible values**:

- `string`: for string values (default)
- `bool`: for `true` and `false` values
- `choice`: for a selection from predefined options (defined in `choice` property)
- `chargemodes`: for a selection of charge modes (`Off`, `Smart`, `Now`), including `None` which results in the param not being set
- `duration`: for duration values (e.g., `5m`, `1h30m`, `10s`)
- `float`: for floating point numbers
- `int`: for integer values
- `list`: for a list of strings (newline-separated in textarea), e.g., used for defining a list of `identifiers` for vehicles
- `device`: for a reference to another configured device by name (requires `class`, see below). The UI creates the referenced device from within the form, deletes it together with the referencing device, and renders the value as the device name

### `choice`

`choice` defines the list of possible values when `type: choice` is used. The user can select one value from this list via a dropdown.

### `class`

`class` defines the device class (`charger`, `meter`, `tariff`) of the referenced device when `type: device` is used.

### `usage`

`usage` sets the context the nested device modal opens with for `type: device` params, e.g. `switch` for a charger that only offers switchable sockets, or `grid` for a tariff. If omitted, the context of the referencing device is inherited (e.g. a `merged` grid tariff references grid tariffs).

**Format**: Array of strings

**Example**:

```yaml
- name: schema
  type: choice
  choice: ["https", "http"]
  default: https

- name: channel
  type: choice
  choice: ["general", "feedIn", "controlledLoad"]
  required: true
```

### `advanced`

`advanced: true` marks a parameter as advanced. Advanced parameters are hidden by default in the UI and can be expanded by the user. Mostly used for non-required params that are meant for users with advanced needs and knowledge.

### `readonly`

`readonly: true` marks a display-only parameter whose value comes from its `service`, e.g. a value the user copies into another system. It is shown with a copy button, never saved in the device config and not validated as required. Templates with an `auth` block list it in `auth.params` to show it in the login step. After the login it moves to the advanced section.

### `default` from device

`default` also accepts a plugin config that reads the value from the device, if the user leaves the parameter empty. It is declared once and used by both the form and `render`:

```yaml
params:
  - name: maxacpower
    default:
      source: modbus
      register:
        address: 30075
        type: holding
        decode: uint32
render: |
  maxacpower: {{ .maxacpower:default }}
```

- The value `<param>:default` is a plugin config in a single line. It provides the configured value or else the device value, see the `default` plugin
- The connection is added automatically for `modbus` and `sunspec` sources if the template has a `modbus` parameter
- A fixed `id` in the plugin config replaces the configured one, e.g. if the inverter has another id than its grid meter
- Defaults shared by several templates are suffixed definitions in `defaults.yaml` or a separate `defaults-*.yaml`, e.g. `- name: maxacpower+sunspec`
- Values may reference other parameters, e.g. `address: 0xE{{ .storageunit }}44`
- Other connections are declared in the plugin config, e.g. `source: sma` with `uri: "{{ .host }}"` and `password: "{{ .password }}"` for SMA Speedwire
- The form reads the value once the connection and all required parameters referenced in the plugin config are filled
- It implies `fallback: true` and cannot be combined with `service`

### `fallback`

`fallback: true` marks an optional parameter whose empty value is read from the device at runtime, usually via the `default` plugin. Its `service` must provide the same value. Do not set it if an empty value means something else, e.g. no limit. The form shows the device value below the field, so the parameter needs no `help` saying so. Do not combine it with `required`.

### `help`

`help` expects language specific help texts via `generic` (language independent), `de`, `en`

### `service`

`service` specifies an API endpoint that provides dynamic data or suggestions for this parameter during configuration. When set, the UI will call this service to provide auto-completion or pre-populated options to the user.

**Format**: `service-name/endpoint` or `service-name/endpoint?param1={param1}&param2={param2}`

Built-in `auth/origin` and `auth/redirecturi` return the url and OAuth callback url of this instance. With `?public` they return the public https origin (remote access, or an https external url) and nothing if there is none.

Parameters from other params can be referenced using `{param-name}` syntax, which will be replaced with the user's input for that parameter. `{template}` is the name of the selected template. The endpoint is only called once all referenced required parameters have a value. Referenced optional parameters, e.g. `user` or `password`, are replaced with an empty string while empty, so the service must handle missing values. The endpoint is called every time a referenced parameter value changes.

**Response formats**:

Service endpoints return either an array of strings (e.g., `["value1", "value2"]`) or an array of objects with context:

```json
[
  {
    "value": "192.168.1.10",
    "label": "inverter.local",
    "hint": "SMA",
    "match": true,
    "used": false
  }
]
```

- `value`: written to the field (required)
- `label`: secondary line below the value
- `hint`: shown on the right, e.g. a brand
- `match`: the entry fits the current context, listed in a separate group on top
- `used`: the entry is already taken by another device, listed last

A service that is still collecting data answers with the `Retry-After` header (seconds). The UI shows a searching indicator and fetches again after that time.

**UI behaviour**:

Values are shown as suggestions, not strict selections - users can always enter custom text values. The UI handles service responses differently based on the parameter configuration and response content:

- **Auto-fill (prepopulation)**: If the service returns exactly **one** value (or exactly one unused `match` for object responses), the parameter is **required**, and the field is currently **empty**, the value will be automatically filled into the field. If the service request changes, e.g. because of another host, the auto-filled value is replaced, or removed if the new response does not contain exactly one value. Values entered by the user or loaded from a saved device are never replaced. A field cleared by the user stays empty until the service request changes.

- **Device value**: If the parameter sets `fallback: true` and the service returns exactly **one** non-zero value, it is shown below the field as device value. The field stays empty and gets no suggestions, nothing is saved unless the user enters a value.

- **Dropdown suggestions**: In all other cases (multiple values, non-required parameter, or field already has a value), the returned values are shown as a datalist (strings) or a combobox with grouping (objects) for the user to select from or ignore.

- **Empty response**: If the service returns an empty array or no data, the field remains a regular text input.

**Available services**:

- **Network**

  `network/hosts?template={template}`: Lists the hosts of the local network found by mDNS, SSDP and the neighbor table of the operating system, with hostname and vendor. Hosts matching the template's `discovery` hints are marked. The `host` param uses it by default.

  `EVCC_DISCOVERY_HOSTS` replaces the scan with a static list, e.g. where the network is not reachable: `[{"ip": "192.168.1.10", "mac": "00:15:BB:12:34:56", "hostname": "sma3009876543"}]`. An empty list `[]` disables discovery.

- **Hardware**

  `hardware/serial`: Lists available serial ports on the system

- **Modbus**

  `modbus/read?...`: Reads a value from a modbus register (for validation/testing)

  `wordorder=little` reads 32 bit encodings with swapped words, same as the `s` suffix (`float32s`). Use it if the word order is a template parameter: `encoding=float32&wordorder={endianness}`.

  The `modbus` service supports a special `{modbus}` parameter that will be automatically expanded to the appropriate connection parameters based on the user's modbus configuration:

  ```yaml
  # Template definition
  - name: voltage
    service: modbus/read?address=100&type=holding&{modbus}
  # Expanded for TCP connection:
  # modbus/read?address=100&type=holding&uri=192.168.1.10:502&id=1

  # Expanded for RTU connection:
  # modbus/read?address=100&type=holding&device=/dev/ttyUSB0&baudrate=9600&id=1
  ```

- **SMA Speedwire**

  `speedwire/read?uri={host}&password={password}&value=BatteryCapacity&scale=0.001`: Reads a value from an SMA device. `value` is a value name of the [sunny](https://gitlab.com/bboehmke/sunny) library.

- **Home Assistant**

  `homeassistant/instances`: Auto-discovers Home Assistant instances on the network

  `homeassistant/entities?uri={uri}&domain=sensor`: Lists entities from a Home Assistant instance filtered by domain(s). Multiple domains can be comma-separated (e.g., `domain=sensor,binary_sensor` or `domain=number,input_number`)

## `render`

`render` contains the internal device configuration. All `param` `name` values can be used as a template variable, e.g. `{{ .host }}` for a param named `host`. The content is a go template, so all of go template feature can be used, e.g. `{{- if ... }}` statements, etc.

`render` is evaluated once when the device is configured. Plugin fields like the HTTP `uri` and `body` are go templates themselves and are evaluated on every request (sprig functions plus `addDate` and `timeRound`). Time-dependent expressions must be deferred to request time by wrapping them in a raw string, otherwise `now` freezes at config time:

```yaml
uri: https://example.org/forecast?from={{ `{{ now | date "2006-01-02" }}` }}&to={{ `{{ addDate now 0 0 5 | date "2006-01-02" }}` }}
```

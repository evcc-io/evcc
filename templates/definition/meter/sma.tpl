{{ define "sma-maxacpower" }}
maxacpower: # nameplate rating
  {{- include "sma-rating-discharge" . | indent 2 }}
{{- end }}

{{ define "sma-capacity" }}
capacity: # nameplate rating
  source: modbus
  {{- include "modbus" . | indent 2 }}
  register:
    address: 40187 # SMA Modbus Profile: Bat.CapacRtgWh, nominal battery capacity (Wh)
    type: holding
    decode: uint32nan
  scale: 0.001 # Wh to kWh
{{- end }}

{{ define "sma-battery-power" }}
maxchargepower: # nameplate rating
  {{- include "sma-rating-charge" . | indent 2 }}
maxdischargepower: # nameplate rating
  {{- include "sma-rating-discharge" . | indent 2 }}
{{- end }}

{{ define "sma-rating-charge" }}
source: modbus
{{- include "modbus" . }}
register:
  address: 33019 # SMA Modbus Profile: Inverter.WMaxInRtg, nominal power consumption (negative W)
  type: holding
  decode: int32nan
scale: -1
{{- end }}

{{ define "sma-rating-discharge" }}
source: modbus
{{- include "modbus" . }}
register:
  address: 30203 # SMA Modbus Profile: Operation.HealthStt.Ok, nominal power (W)
  type: holding
  decode: uint32nan
{{- end }}

{{/* writes a nameplate rating as setpoint, args: ctx, rating (charge|discharge), address, comment, decode, script */}}
{{ define "sma-rated-setpoint" }}
- source: go
  in:
  - name: rated
    type: int
    config:
      source: cached
      cache: 1h # nameplate rating is static
      value:
        {{- include (printf "sma-rating-%s" .rating) .ctx | indent 8 }}
  out:
  - name: power
    type: int
    config:
      source: modbus
      {{- include "modbus" .ctx | indent 6 }}
      register:
        address: {{ .address }} # {{ .comment }}
        type: writemultiple
        decode: {{ default "uint32" .decode }}
  script: |
    if rated <= 0 { panic("nameplate rating unavailable") } // NaN decodes as 0, never write it as limit
    {{ default "rated" .script }}
{{- end }}

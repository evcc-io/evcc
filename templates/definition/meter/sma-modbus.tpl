{{ define "sma-maxacpower" }}
maxacpower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ with .maxacpower }}{{ . }}{{ end }}
  fallback:
    source: modbus
    {{- include "modbus" . | indent 4 }}
    register:
      address: 30203 # SMA Modbus Profile: Operation.HealthStt.Ok, nominal power (W)
      type: holding
      decode: uint32nan
{{- end }}

{{ define "sma-capacity" }}
capacity: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ with .capacity }}{{ . }}{{ end }}
  fallback:
    source: modbus
    {{- include "modbus" . | indent 4 }}
    register:
      address: 40187 # SMA Modbus Profile: Bat.CapacRtgWh, nominal battery capacity (Wh)
      type: holding
      decode: uint32nan
    scale: 0.001 # Wh to kWh
{{- end }}

{{ define "sma-battery-power" }}
maxchargepower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ with .maxchargepower }}{{ . }}{{ end }}
  fallback:
    {{- include "sma-rating-charge" . | indent 4 }}
maxdischargepower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ with .maxdischargepower }}{{ . }}{{ end }}
  fallback:
    {{- include "sma-rating-discharge" . | indent 4 }}
{{- end }}

{{ define "sma-rating-charge" }}
source: modbus
{{- include "modbus" . }}
register:
  address: 40189 # SMA Modbus Profile: BatConv.WMaxCha, maximum battery converter charge power (W)
  type: holding
  decode: uint32nan
{{- end }}

{{ define "sma-rating-discharge" }}
source: modbus
{{- include "modbus" . }}
register:
  address: 40191 # SMA Modbus Profile: BatConv.WMaxDsch, maximum battery converter discharge power (W)
  type: holding
  decode: uint32nan
{{- end }}

{{/* writes the configured power limit or the nameplate rating as setpoint, args: ctx, rating (charge|discharge), address, comment, decode, scale, gridcharge (use gridchargepower) */}}
{{ define "sma-rated-setpoint" }}
- source: fallback
  {{- if .gridcharge }}
  value: {{ include "gridchargepower-setpoint" .ctx }}
  limit: {{ include "gridchargepower-limit" .ctx }}
  {{- else }}
  value: {{ with index .ctx (printf "max%spower" .rating) }}{{ . }}{{ end }} # configured value overrides the rating
  {{- end }}
  fallback:
    {{- include (printf "sma-rating-%s" .rating) .ctx | indent 4 }}
  {{- with .scale }}
  scale: {{ . }}
  {{- end }}
  set:
    source: modbus
    {{- include "modbus" .ctx | indent 4 }}
    register:
      address: {{ .address }} # {{ .comment }}
      type: writemultiple
      decode: {{ default "uint32" .decode }}
{{- end }}

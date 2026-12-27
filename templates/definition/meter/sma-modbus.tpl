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

{{/* writes the configured power limit or the nameplate rating as setpoint, args: ctx, rating (charge|discharge), address, comment, decode, scale */}}
{{ define "sma-rated-setpoint" }}
- source: fallback
  value: {{ with index .ctx (printf "max%spower" .rating) }}{{ . }}{{ end }} # configured value overrides the rating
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

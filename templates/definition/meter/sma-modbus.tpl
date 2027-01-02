{{/* writes the configured power limit or the nameplate rating as setpoint, args: ctx, rating (charge|discharge), address, comment, decode, scale, get (overrides the configured power limit) */}}
{{ define "sma-rated-setpoint" }}
- source: write
  get: {{ default (index .ctx (printf "max%spower:default" .rating)) .get }}
  set:
    source: modbus
    {{- include "modbus" .ctx | indent 4 }}
    register:
      address: {{ .address }} # {{ .comment }}
      type: writemultiple
      decode: {{ default "uint32" .decode }}
    {{- with .scale }}
    scale: {{ . }}
    {{- end }}
{{- end }}

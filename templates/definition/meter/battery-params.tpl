{{ define "battery-capacity" }}
capacity: {{ .capacity }} # kWh
{{- end }}

{{ define "battery-minmaxsoc" }}
minsoc: {{ .minsoc }} # %
maxsoc: {{ .maxsoc }} # %
{{- end }}

{{ define "battery-power" }}
maxchargepower: {{ .maxchargepower }} # W
maxdischargepower: {{ .maxdischargepower }} # W
{{- end }}

{{ define "battery-params" }}
{{- include "battery-capacity" . }}
{{- include "battery-minmaxsoc" . }}
{{- include "battery-power" . }}
{{- end }}

{{/* configured grid charge power, capped at a configured maximum charge power, 0 if not configured */}}
{{ define "gridchargepower" }}
{{- $power := int .gridchargepower }}
{{- if gt (int .maxchargepower) 0 }}
{{- $power = min $power (int .maxchargepower) }}
{{- end }}
{{- $power }}
{{- end }}

{{/* power to write for forced charging from grid, falls back to the maximum charge power */}}
{{ define "gridchargepower-setpoint" }}
{{- $power := include "gridchargepower" . | int }}
{{- if gt $power 0 }}{{ $power }}{{ else }}{{ .maxchargepower }}{{ end }}
{{- end }}

{{ define "battery-gridchargepower" }}
gridchargepower: {{ include "gridchargepower" . }} # W
{{- end }}

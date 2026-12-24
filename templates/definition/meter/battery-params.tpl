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

{{/* power for forced charging from grid: configured value capped at maxchargepower, defaults to maxchargepower */}}
{{ define "gridchargepower-setpoint" }}
{{- $max := int .maxchargepower }}
{{- $power := int .gridchargepower }}
{{- if le $power 0 }}{{ .maxchargepower }}
{{- else if gt $max 0 }}{{ min $power $max }}
{{- else }}{{ $power }}
{{- end }}
{{- end }}

{{ define "battery-gridchargepower" }}
gridchargepower: {{ include "gridchargepower-setpoint" . }} # W
{{- end }}

{{/* true if the setpoint has to be capped at the device rating: a configured maxchargepower overrides the rating */}}
{{ define "gridchargepower-limit" }}
{{- le (int .maxchargepower) 0 }}
{{- end }}

{{/* like battery-gridchargepower for devices providing a rating, args: ctx, rating (plugin config) */}}
{{ define "battery-gridchargepower-rated" }}
gridchargepower:
  source: fallback
  value: {{ include "gridchargepower-setpoint" .ctx }}
  limit: {{ include "gridchargepower-limit" .ctx }}
  fallback:
    {{- .rating | indent 4 }}
{{- end }}

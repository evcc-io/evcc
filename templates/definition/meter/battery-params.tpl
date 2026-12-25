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

{{/* power for forced charging from grid: gridchargepower if configured, otherwise maxchargepower */}}
{{ define "gridchargepower-setpoint" }}
{{- or (int .gridchargepower) .maxchargepower }}
{{- end }}

{{/* true if the setpoint has to be capped at the device rating: a configured maxchargepower overrides the rating */}}
{{ define "gridchargepower-limit" }}
{{- le (int .maxchargepower) 0 }}
{{- end }}

{{/* publishes the setpoint of devices providing a rating, args: ctx, rating (plugin config) */}}
{{ define "battery-gridchargepower-rated" }}
gridchargepower:
  source: fallback
  value: {{ include "gridchargepower-setpoint" .ctx }}
  limit: {{ include "gridchargepower-limit" .ctx }}
  fallback:
    {{- .rating | indent 4 }}
{{- end }}

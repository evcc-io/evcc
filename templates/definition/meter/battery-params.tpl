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

{{ define "battery-gridchargepower" }}
gridchargepower: {{ include "gridchargepower-setpoint" . }} # W
{{- end }}

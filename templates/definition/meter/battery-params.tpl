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

{{/* same as plugin config, for templates with a device default for maxchargepower. Capped at the device value unless maxchargepower is configured */}}
{{ define "gridchargepower-source" }}
{{- $max := index . "maxchargepower:default" }}
{{- if not (int .gridchargepower) }}{{ $max }}
{{- else if int .maxchargepower }}{source: const, value: {{ int .gridchargepower }}}
{{- else }}{source: default, value: {{ int .gridchargepower }}, limit: true, default: {{ $max }}}
{{- end }}
{{- end }}

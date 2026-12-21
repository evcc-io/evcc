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

{{/* fails a nameplate rating read <= 0 (Modbus NaN decodes as 0), so it is neither cached nor written as limit. args: ctx, rating (include name) */}}
{{ define "rating-available" }}
source: go
in:
- name: nameplate
  type: int
  config:
    {{- include .rating .ctx | indent 4 }}
script: |
  if nameplate <= 0 { panic("nameplate rating unavailable") }
  nameplate
{{- end }}

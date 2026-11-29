{{ define "sunspec-maxacpower" }}
maxacpower: # nameplate rating
  source: sunspec
  {{- include "modbus" . | indent 2 }}
  value:
    - 120:WRtg
    - 702:WMaxRtg
{{- end }}

{{ define "sunspec-maxacpower-tcp" }}
maxacpower: # nameplate rating
  source: sunspec
  {{- include "modbus-connection" . | indent 2 }}
  id: 1
  value:
    - 120:WRtg
    - 702:WMaxRtg
{{- end }}

{{ define "sunspec-capacity" }}
{{- if .capacity }}
{{- include "battery-capacity" . }}
{{- else }}
capacity: # nameplate rating
  source: sunspec
  {{- include "modbus" . | indent 2 }}
  value: 802:WHRtg
  scale: 0.001 # Wh to kWh
{{- end }}
{{- end }}

{{ define "sunspec-capacity-tcp" }}
{{- if .capacity }}
{{- include "battery-capacity" . }}
{{- else }}
capacity: # nameplate rating
  source: sunspec
  {{- include "modbus-connection" . | indent 2 }}
  id: 1
  value: 802:WHRtg
  scale: 0.001 # Wh to kWh
{{- end }}
{{- end }}

{{ define "sunspec-battery-power" }}
{{- if .maxchargepower }}
maxchargepower: {{ .maxchargepower }} # W
{{- else }}
maxchargepower: # nameplate rating
  source: sunspec
  {{- include "modbus" . | indent 2 }}
  value: 802:WChaRteMax
{{- end }}
{{- if .maxdischargepower }}
maxdischargepower: {{ .maxdischargepower }} # W
{{- else }}
maxdischargepower: # nameplate rating
  source: sunspec
  {{- include "modbus" . | indent 2 }}
  value: 802:WDisChaRteMax
{{- end }}
{{- end }}

{{ define "sunspec-battery-power-tcp" }}
{{- if .maxchargepower }}
maxchargepower: {{ .maxchargepower }} # W
{{- else }}
maxchargepower: # nameplate rating
  source: sunspec
  {{- include "modbus-connection" . | indent 2 }}
  id: 1
  value: 802:WChaRteMax
{{- end }}
{{- if .maxdischargepower }}
maxdischargepower: {{ .maxdischargepower }} # W
{{- else }}
maxdischargepower: # nameplate rating
  source: sunspec
  {{- include "modbus-connection" . | indent 2 }}
  id: 1
  value: 802:WDisChaRteMax
{{- end }}
{{- end }}

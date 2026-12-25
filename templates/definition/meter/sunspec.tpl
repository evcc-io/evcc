{{ define "sunspec-maxacpower" }}
maxacpower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .maxacpower }}
  fallback:
    source: sunspec
    {{- include "modbus" . | indent 4 }}
    value:
      - 120:WRtg
      - 702:WMaxRtg
{{- end }}

{{ define "sunspec-maxacpower-tcp" }}
maxacpower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .maxacpower }}
  fallback:
    source: sunspec
    {{- include "modbus-connection" . | indent 4 }}
    id: 1
    value:
      - 120:WRtg
      - 702:WMaxRtg
{{- end }}

{{ define "sunspec-capacity" }}
capacity: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .capacity }}
  fallback:
    source: sunspec
    {{- include "modbus" . | indent 4 }}
    value:
      - 802:WHRtg
      - 713:WHRtg
      - 120:WHRtg
    scale: 0.001 # Wh to kWh
{{- end }}

{{ define "sunspec-capacity-tcp" }}
capacity: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .capacity }}
  fallback:
    source: sunspec
    {{- include "modbus-connection" . | indent 4 }}
    id: 1
    value:
      - 802:WHRtg
      - 713:WHRtg
      - 120:WHRtg
    scale: 0.001 # Wh to kWh
{{- end }}

{{ define "sunspec-minmaxsoc" }}
{{- if gt (int .minsoc) 0 }}
minsoc: {{ .minsoc }} # %
{{- else }}
minsoc: # no fallback plugin: it reads only once and rejects 0, but the reserve can change and 0 % is valid
  source: sunspec
  {{- include "modbus" . | indent 2 }}
  value:
    - 802:SoCRsvMin
    - 124:MinRsvPct
  nan: true
{{- end }}
{{- if and (gt (int .maxsoc) 0) (lt (int .maxsoc) 100) }}
maxsoc: {{ .maxsoc }} # %
{{- else }}
maxsoc: # 100 if not provided by the device
  source: sunspec
  {{- include "modbus" . | indent 2 }}
  value:
    - 802:SocRsvMax
    - 802:SoCMax
  nan: true
{{- end }}
{{- end }}

{{ define "sunspec-battery-power" }}
maxchargepower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .maxchargepower }}
  fallback:
    source: sunspec
    {{- include "modbus" . | indent 4 }}
    value:
      - 802:WChaRteMax
      - 702:WChaRteMaxRtg
      - 120:MaxChaRte
      - 124:WChaMax
      - 120:WRtg # inverter AC rating as last resort
      - 702:WMaxRtg
maxdischargepower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .maxdischargepower }}
  fallback:
    source: sunspec
    {{- include "modbus" . | indent 4 }}
    value:
      - 802:WDisChaRteMax
      - 702:WDisChaRteMaxRtg
      - 120:MaxDisChaRte
      - 120:WRtg # inverter AC rating as last resort
      - 702:WMaxRtg
{{- end }}

{{ define "sunspec-battery-power-tcp" }}
maxchargepower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .maxchargepower }}
  fallback:
    source: sunspec
    {{- include "modbus-connection" . | indent 4 }}
    id: 1
    value:
      - 802:WChaRteMax
      - 702:WChaRteMaxRtg
      - 120:MaxChaRte
      - 124:WChaMax
      - 120:WRtg # inverter AC rating as last resort
      - 702:WMaxRtg
maxdischargepower: # nameplate rating, a configured value overrides it
  source: fallback
  value: {{ .maxdischargepower }}
  fallback:
    source: sunspec
    {{- include "modbus-connection" . | indent 4 }}
    id: 1
    value:
      - 802:WDisChaRteMax
      - 702:WDisChaRteMaxRtg
      - 120:MaxDisChaRte
      - 120:WRtg # inverter AC rating as last resort
      - 702:WMaxRtg
{{- end }}

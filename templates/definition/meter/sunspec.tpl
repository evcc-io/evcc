{{ define "sunspec-maxacpower" }}
maxacpower: # nameplate rating, a configured value overrides it
  source: default
  value: {{ .maxacpower }}
  default:
    source: sunspec
    {{- include "modbus" . | indent 4 }}
    value:
      - 120:WRtg
      - 702:WMaxRtg
{{- end }}

{{ define "sunspec-maxacpower-tcp" }}
maxacpower: # nameplate rating, a configured value overrides it
  source: default
  value: {{ .maxacpower }}
  default:
    source: sunspec
    {{- include "modbus-connection" . | indent 4 }}
    id: 1
    value:
      - 120:WRtg
      - 702:WMaxRtg
{{- end }}

{{ define "sunspec-capacity" }}
capacity: # nameplate rating, a configured value overrides it
  source: default
  value: {{ .capacity }}
  default:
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
  source: default
  value: {{ .capacity }}
  default:
    source: sunspec
    {{- include "modbus-connection" . | indent 4 }}
    id: 1
    value:
      - 802:WHRtg
      - 713:WHRtg
      - 120:WHRtg
    scale: 0.001 # Wh to kWh
{{- end }}

{{ define "sunspec-battery-power" }}
maxchargepower: # nameplate rating, a configured value overrides it
  source: default
  value: {{ .maxchargepower }}
  default:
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
  source: default
  value: {{ .maxdischargepower }}
  default:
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
  source: default
  value: {{ .maxchargepower }}
  default:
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
  source: default
  value: {{ .maxdischargepower }}
  default:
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

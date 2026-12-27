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

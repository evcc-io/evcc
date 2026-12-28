{{ define "sunspec-minmaxsoc" }}
{{- if gt (int .minsoc) 0 }}
minsoc: {{ .minsoc }} # %
{{- else }}
minsoc: # no default plugin: it reads only once and rejects 0, but the reserve can change and 0 % is valid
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

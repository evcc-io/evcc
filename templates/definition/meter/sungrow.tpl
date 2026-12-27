{{ define "sungrow-bdc-rating" }}
source: modbus
{{- include "modbus" . }}
register:
  address: 5627 # BDC rated power (0.1 kW)
  type: input
  decode: uint16
scale: 100 # 0.1 kW to W
{{- end }}

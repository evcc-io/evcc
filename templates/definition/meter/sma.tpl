{{ define "sma-maxacpower" }}
maxacpower: # nameplate rating
  source: modbus
  {{- include "modbus" . | indent 2 }}
  register:
    address: 30203 # SMA Modbus Profile: Operation.HealthStt.Ok, nominal power (W)
    type: holding
    decode: uint32nan
{{- end }}

{{ define "sma-capacity" }}
capacity: # nameplate rating
  source: modbus
  {{- include "modbus" . | indent 2 }}
  register:
    address: 40187 # SMA Modbus Profile: Bat.CapacRtgWh, nominal battery capacity (Wh)
    type: holding
    decode: uint32nan
  scale: 0.001 # Wh to kWh
{{- end }}

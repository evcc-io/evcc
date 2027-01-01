{{- define "modbus" }}
id: {{ .id }}
{{- include "modbus-connection" . }}
{{- end }}

{{- define "modbus-connection" }}
{{- if or (eq .modbus "rs485serial") .rs485serial }}
# RS485 via adapter (Modbus RTU)
device: {{ .device }}
baudrate: {{ .baudrate }}
comset: {{ .comset }}
{{- else if or (eq .modbus "rs485tcpip") .rs485tcpip }}
# RS485 via TCP/IP (Modbus RTU)
uri: {{ joinHostPort .host .port }}
rtu: true
{{- else if or (eq .modbus "tcpip") .tcpip }}
# Modbus TCP
uri: {{ joinHostPort .host .port }}
rtu: false
{{- if .tls }}
tls: true
{{- if .insecure }}
insecure: true
{{- end }}
{{- if or .clientcert .clientkey }}
clientcert: {{ .clientcert }}
clientkey: {{ .clientkey }}
{{- end }}
{{- end }}
{{- else if or (eq .modbus "udp") .udp }}
# Modbus UDP with RTU framing
uri: {{ joinHostPort .host .port }}
udp: true
rtu: true
{{- else if or (eq .modbus "udpmbap") .udpmbap }}
# Modbus UDP with MBAP framing, not RTU over UDP
uri: {{ joinHostPort .host .port }}
udp: true
rtu: false
{{- else }}
# configuration error - should not happen
modbusConnectionTypeNotDefined: {{ .modbus }}
{{- end }}
{{- if .delay }}
delay: {{ .delay }}
{{- end }}
{{- if .timeout }}
timeout: {{ .timeout }}
{{- end }}
{{- end }}

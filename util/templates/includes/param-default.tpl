{{/* plugin config of the `<param>:default` value, args: ctx, value, config (param default), default (rendered config), modbus (add device connection) */}}
{{ define "param-default" }}
source: default
value: {{ with .value }}{{ . }}{{ end }}
default:
  {{- .default | nindent 2 }}
  {{- if .modbus }}
  {{- /* a fixed id addresses another unit */}}
  {{- if .config.id }}
  {{- include "modbus-connection" .ctx | indent 2 }}
  {{- else }}
  {{- include "modbus" .ctx | indent 2 }}
  {{- end }}
  {{- end }}
{{- end }}

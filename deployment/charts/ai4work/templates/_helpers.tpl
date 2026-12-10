{{- define "ai4work.labels" -}}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/part-of: ai4work
{{- end -}}

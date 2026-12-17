{{- /*
SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
SPDX-License-Identifier: MIT
*/ -}}
{{- define "periscope.name" -}}periscope{{- end -}}
{{- define "periscope.fullname" -}}{{ .Release.Name }}-periscope{{- end -}}
{{- define "periscope.labels" -}}
app.kubernetes.io/name: periscope
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

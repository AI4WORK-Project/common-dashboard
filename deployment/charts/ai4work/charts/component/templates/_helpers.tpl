{{- /*
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
*/ -}}
{{- /* Aliases are camelCase (swsAdapter); Kubernetes names must be lowercase (sws-adapter). */ -}}
{{- define "component.name" -}}
{{- .Chart.Name | kebabcase -}}
{{- end -}}
{{- define "component.fullname" -}}
{{- printf "%s-%s" .Release.Name (include "component.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- define "component.labels" -}}
app.kubernetes.io/name: {{ include "component.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/part-of: ai4work
{{- end -}}

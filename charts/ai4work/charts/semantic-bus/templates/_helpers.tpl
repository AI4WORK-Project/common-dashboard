{{- /*
SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
SPDX-License-Identifier: MIT
*/}}
{{- define "semantic-bus.fullname" -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Kubernetes recommended labels (app.kubernetes.io/*), so the D4.8 inspection
environment and any cluster tooling can find every object of a release.
*/}}
{{- define "semantic-bus.labels" -}}
{{ include "semantic-bus.selectorLabels" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/component: semantic-enrichment
app.kubernetes.io/part-of: ai4work
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{/* Stable across upgrades: never add a label here that changes per release. */}}
{{- define "semantic-bus.selectorLabels" -}}
app.kubernetes.io/name: {{ include "semantic-bus.fullname" . }}
{{- end -}}

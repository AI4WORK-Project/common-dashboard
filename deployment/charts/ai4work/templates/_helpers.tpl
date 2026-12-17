{{- /*
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
*/ -}}
{{- define "ai4work.labels" -}}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/part-of: ai4work
{{- end -}}

{{/* Where browsers reach Keycloak's sign-in pages: gateway.auth.publicUrl, else auth.<baseDomain> (https with a TLS Ingress). */}}
{{- define "ai4work.authPublicUrl" -}}
{{- $g := .Values.gateway -}}
{{- $g.auth.publicUrl | default (printf "%s://auth.%s" (ternary "https" "http" (and $g.ingress.enabled (not (empty $g.ingress.tlsSecret)))) $g.baseDomain) -}}
{{- end }}

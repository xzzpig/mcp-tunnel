{{/* Keep existing names and immutable selectors across upgrades. */}}
{{- define "tunnel.fullname" -}}
{{- .Values.fullnameOverride | default .Release.Name -}}
{{- end -}}

{{- define "tunnel.secret" -}}
{{- .Values.existingSecret | default (printf "%s-relay" (include "tunnel.fullname" .)) -}}
{{- end -}}

{{- define "tunnel.selector" -}}
app: {{ .Release.Name | quote }}
{{- end -}}

{{- define "tunnel.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" | quote }}
app.kubernetes.io/name: {{ .Values.nameOverride | default .Chart.Name | quote }}
app.kubernetes.io/instance: {{ .Release.Name | quote }}
app.kubernetes.io/version: {{ .Chart.AppVersion | replace "+" "_" | trunc 63 | trimSuffix "-" | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
{{- end -}}

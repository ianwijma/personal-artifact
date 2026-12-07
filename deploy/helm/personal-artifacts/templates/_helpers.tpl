{{- define "pa.name" -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "pa.labels" -}}
app.kubernetes.io/name: personal-artifacts
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end -}}

{{- define "pa.selector" -}}
app.kubernetes.io/name: personal-artifacts
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "pa.secretName" -}}
{{- if .Values.existingSecret -}}{{ .Values.existingSecret }}{{- else -}}{{ include "pa.name" . }}{{- end -}}
{{- end -}}

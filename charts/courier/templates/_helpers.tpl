{{- define "courier.labels" -}}
app.kubernetes.io/part-of: courier
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version }}
{{- end -}}

{{- define "courier.selector" -}}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/name: {{ .name }}
{{- end -}}

{{- define "courier.fullname" -}}
{{ .root.Release.Name }}-{{ .name }}
{{- end -}}

{{- define "courier.mongoUri" -}}
{{- if .Values.mongodb.external -}}{{ .Values.mongodb.external }}{{- else -}}mongodb://{{ .Release.Name }}-mongodb:27017{{- end -}}
{{- end -}}

{{- define "courier.redisUrl" -}}
{{- if .Values.redis.external -}}{{ .Values.redis.external }}{{- else -}}redis://{{ .Release.Name }}-redis:6379/0{{- end -}}
{{- end -}}

{{- define "courier.rabbitUrl" -}}
{{- if .Values.rabbitmq.external -}}{{ .Values.rabbitmq.external }}{{- else -}}amqp://{{ .Values.rabbitmq.username }}:{{ .Values.rabbitmq.password }}@{{ .Release.Name }}-rabbitmq:5672/{{- end -}}
{{- end -}}

{{/* Hardened pod and container security settings shared by every service. */}}
{{- define "courier.podSecurity" -}}
securityContext:
  runAsNonRoot: true
  runAsUser: 65532
  seccompProfile:
    type: RuntimeDefault
{{- end -}}

{{- define "courier.containerSecurity" -}}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop: ["ALL"]
{{- end -}}

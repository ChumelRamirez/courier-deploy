{{/*
A gRPC backend: Deployment + ClusterIP Service, probed with Kubernetes'
built-in gRPC health checks (grpc.health.v1 is served by every service).
Args: dict "root" $ "name" "chat" "cfg" .Values.chat "env" (list of env entries)
*/}}
{{- define "courier.grpcService" -}}
{{- $ctx := dict "root" .root "name" .name -}}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ include "courier.fullname" $ctx }}
  labels:
    {{- include "courier.labels" .root | nindent 4 }}
    {{- include "courier.selector" $ctx | nindent 4 }}
spec:
  replicas: {{ .cfg.replicas }}
  selector:
    matchLabels: {{- include "courier.selector" $ctx | nindent 6 }}
  template:
    metadata:
      labels: {{- include "courier.selector" $ctx | nindent 8 }}
      annotations:
        checksum/secret: {{ include (print .root.Template.BasePath "/secret.yaml") .root | sha256sum }}
        {{- with .root.Values.podRestartToken }}
        courier/restart-token: {{ . | quote }}
        {{- end }}
    spec:
      {{- include "courier.podSecurity" . | nindent 6 }}
      containers:
        - name: {{ .name }}
          image: "{{ .root.Values.image.registry }}/courier-{{ .name }}:{{ .root.Values.image.tag }}"
          imagePullPolicy: {{ .root.Values.image.pullPolicy }}
          {{- include "courier.containerSecurity" . | nindent 10 }}
          ports:
            - name: grpc
              containerPort: {{ .cfg.port }}
          env:
            - name: GRPC_ADDR
              value: ":{{ .cfg.port }}"
            - name: LOG_LEVEL
              value: {{ .root.Values.logLevel | quote }}
            {{- with .root.Values.otlpEndpoint }}
            - name: OTEL_EXPORTER_OTLP_ENDPOINT
              value: {{ . | quote }}
            {{- end }}
            {{- with .env }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
          readinessProbe:
            grpc: { port: {{ .cfg.port }} }
            periodSeconds: 5
          livenessProbe:
            grpc: { port: {{ .cfg.port }} }
            initialDelaySeconds: 10
            periodSeconds: 10
          resources: {{- toYaml .cfg.resources | nindent 12 }}
---
apiVersion: v1
kind: Service
metadata:
  name: {{ include "courier.fullname" $ctx }}
  labels: {{- include "courier.labels" .root | nindent 4 }}
spec:
  selector: {{- include "courier.selector" $ctx | nindent 4 }}
  ports:
    - name: grpc
      port: {{ .cfg.port }}
      targetPort: grpc
      appProtocol: grpc
{{- end -}}

{{- /*
Renders the effective dana configuration so changes roll the single pod.
This file is included by deployment.yaml and produces no manifest of its own.
*/ -}}
{{- $effective := dict "config" .Values.config "persistence" (dict "mountPath" .Values.persistence.mountPath) "masterKeyRef" (dict "secret" (include "dana.masterKeySecretName" .) "key" .Values.masterKey.existingSecretKey) -}}
{{- toJson $effective -}}

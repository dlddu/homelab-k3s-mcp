package mcp

const toolsListJSON = `{
  "tools": [
    {
      "name": "ping",
      "description": "Health-check tool that always returns 'pong'.",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "Ping",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "api_resources",
      "description": "List the resource kinds this cluster actually serves (group, version, kind, plural name, namespaced). Use it to resolve a kind before calling resource_list or resource_get.",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "API Resources",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_list",
      "description": "List any Kubernetes resource by coordinate (apiVersion + kind), returned as the apiserver's table rendering. Namespace is optional; omit it to list across all namespaces. Exercises the list verb only. A kind outside this server's RBAC grant is reported as such rather than retried.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to list, e.g. \"Pod\", \"Deployment\", \"Ingress\"."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Optional; omitted = all namespaces. Rejected for cluster-scoped kinds."
          },
          "labelSelector": {
            "type": "string",
            "description": "Label selector, applied server-side."
          },
          "fieldSelector": {
            "type": "string",
            "description": "Field selector, applied server-side."
          },
          "limit": {
            "type": "integer",
            "minimum": 1,
            "maximum": 500,
            "description": "Page size. Defaults to 100; values above 500 are rejected, not clamped."
          },
          "continue": {
            "type": "string",
            "description": "Continue token from a previous truncated page."
          }
        },
        "required": ["apiVersion", "kind"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "List Resources",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_watch",
      "description": "Observe change events (ADDED/MODIFIED/DELETED) for a coordinate over one bounded window, then return them. Exercises the watch verb only. The stream is not held open across calls: the window closes and the collected events come back, so this is how you wait for a rollout or for a pod to go Ready without polling resource_list. Pass resourceVersion to resume after a previous window. Sensitive kinds (Secret) require human approval, because a stream hands over the whole object exactly as a read does.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to watch, e.g. \"Pod\", \"Deployment\", \"Event\"."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Optional; omitted = all namespaces. Rejected for cluster-scoped kinds."
          },
          "labelSelector": {
            "type": "string",
            "description": "Label selector, applied server-side."
          },
          "fieldSelector": {
            "type": "string",
            "description": "Field selector, applied server-side."
          },
          "watchSeconds": {
            "type": "integer",
            "minimum": 1,
            "maximum": 60,
            "description": "Length of the observation window. Defaults to 10; values above 60 are rejected, not clamped."
          },
          "resourceVersion": {
            "type": "string",
            "description": "Receive only changes after this version. Take it from metadata.resourceVersion of the last event of a previous window."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 민감 종류(예: Secret)를 읽을 때는 필수 — 그 호출은 사람의 승인을 거친다. 그 밖의 종류에서는 쓰이지 않는다."
          }
        },
        "required": ["apiVersion", "kind"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Watch Resources",
        "readOnlyHint": true,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_get",
      "description": "Read one Kubernetes object whole by coordinate and name, or one of its log/scale/status subresources. Exercises the get verb only; name is required, so find the object with resource_list first. Sensitive kinds (Secret) require human approval, and a kind outside this server's RBAC grant is reported as such.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to read, e.g. \"Pod\", \"Deployment\", \"ConfigMap\"."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for namespaced kinds, rejected for cluster-scoped ones."
          },
          "name": {
            "type": "string",
            "description": "Object name."
          },
          "subresource": {
            "type": "string",
            "enum": ["log", "scale", "status"],
            "description": "Subresource to read instead of the object itself."
          },
          "container": {
            "type": "string",
            "description": "subresource=log only. Required when the pod has more than one container."
          },
          "tailLines": {
            "type": "integer",
            "minimum": 1,
            "maximum": 5000,
            "description": "subresource=log only. Lines from the end of the log. Default 200."
          },
          "previous": {
            "type": "boolean",
            "description": "subresource=log only. Read the previous terminated container instance."
          },
          "timestamps": {
            "type": "boolean",
            "description": "subresource=log only. Prefix each line with an RFC3339 timestamp."
          },
          "sinceSeconds": {
            "type": "integer",
            "minimum": 1,
            "description": "subresource=log only. Only return logs newer than this many seconds."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 민감 종류(예: Secret)를 읽을 때는 필수 — 그 호출은 사람의 승인을 거친다. 그 밖의 종류에서는 쓰이지 않는다."
          }
        },
        "required": ["apiVersion", "kind", "name"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Get Resource",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_create",
      "description": "Create named Kubernetes objects without overwriting existing objects. Accepts one manifest object or a YAML/JSON string with one or more documents separated by ---. Each document must contain apiVersion, kind and metadata.name; namespaced objects also need metadata.namespace. Obtains one approval per document, all before the first create. Rejection creates nothing. Stops at the first execution error without rollback or retry and reports created, failed and unattempted coordinates. Existing names fail with 409. Sensitive values are masked in approval context.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "manifest": {
            "oneOf": [{"type": "object"}, {"type": "string", "minLength": 1}],
            "description": "One object or a YAML/JSON document stream. Coordinates come from each document; namespace is never defaulted."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["manifest", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Create Resource",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_update",
      "description": "Replace one Kubernetes object whole (PUT) by coordinate and name, or set a replica count through subresource=scale. Exercises the update verb only and always requires human approval. Without subresource it takes a manifest; with subresource=scale it takes replicas (0 is allowed, negative and missing are rejected, and a kind with no scale subresource such as DaemonSet is refused for having no replicas). Rolling restarts and partial edits are resource_patch, not this tool.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to replace, e.g. \"Deployment\", \"ConfigMap\"."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for namespaced kinds, rejected for cluster-scoped ones."
          },
          "name": {
            "type": "string",
            "description": "Object name. Required; this tool replaces one object, not a selection."
          },
          "subresource": {
            "type": "string",
            "enum": ["scale"],
            "description": "Omit to replace the whole object. scale writes a replica count instead."
          },
          "manifest": {
            "type": "object",
            "description": "The replacement object, sent as a PUT. Whole-object replacement only; rejected with subresource=scale. Its apiVersion, kind and metadata.name must agree with the coordinate."
          },
          "replicas": {
            "type": "integer",
            "minimum": 0,
            "description": "subresource=scale only, where it is required. 0 is allowed; negative is rejected."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Update Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_patch",
      "description": "Apply a patch to one Kubernetes object by coordinate and name. Exercises the patch verb only and always requires human approval. patchType selects merge, strategic, json (RFC 6902) or apply (server-side apply, which also requires fieldManager). A rolling restart is this tool with a strategic patch that sets the kubectl.kubernetes.io/restartedAt pod-template annotation.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to patch, e.g. \"Deployment\", \"ConfigMap\"."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for namespaced kinds, rejected for cluster-scoped ones."
          },
          "name": {
            "type": "string",
            "description": "Object name. Required; this tool patches one object, not a selection."
          },
          "patchType": {
            "type": "string",
            "enum": ["merge", "strategic", "json", "apply"],
            "description": "How the body is interpreted. json is an RFC 6902 operation array; the other three are objects."
          },
          "patch": {
            "type": ["object", "array"],
            "description": "The patch body, sent to the apiserver unchanged. An RFC 6902 array when patchType=json, otherwise a partial object."
          },
          "fieldManager": {
            "type": "string",
            "description": "patchType=apply only, where it is required. Server-side apply records it as the owner of the fields this patch sets."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "patchType", "patch", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Patch Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_delete",
      "description": "Delete one Kubernetes object by coordinate and name. Exercises the delete verb only and always requires human approval. name is required and there is no selector argument: deleting a selection is the deletecollection verb, which resource_delete_collection holds. gracePeriodSeconds overrides the kind's own termination grace period, and 0 means do not wait. The call is answered when the apiserver accepts it, which is before finalizers and the grace period have run.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to delete, e.g. \"Pod\", \"ConfigMap\"."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for namespaced kinds, rejected for cluster-scoped ones."
          },
          "name": {
            "type": "string",
            "description": "Object name. Required; this tool removes one object, not a selection."
          },
          "gracePeriodSeconds": {
            "type": "integer",
            "minimum": 0,
            "description": "Seconds to wait before the object is removed, overriding the kind's default. 0 removes it without waiting."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Delete Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_delete_collection",
      "description": "Delete a selection of Kubernetes objects in one namespace, chosen by label and/or field selector. Exercises the deletecollection verb only and always requires human approval. namespace is required and there is no all-namespaces path; there is no name argument either, because deleting one named object is the delete verb, which resource_delete holds. Omitting both selectors selects every object of that kind in the namespace. Before asking for approval the server lists what would go and puts the count and the names on the approval screen (the first 20 when there are more), and a selector that matches nothing is reported without an approval request and without deleting anything. If the selection changes between approval and execution the call is refused and needs a new approval. The call is answered when the apiserver accepts it, which is before finalizers and grace periods have run.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\" or \"apps/v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to delete, e.g. \"Pod\", \"ConfigMap\". Cluster-scoped kinds are rejected."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required; this tool has no all-namespaces path."
          },
          "labelSelector": {
            "type": "string",
            "description": "Label selector, applied server-side. Optional; omitted leaves this half of the selection unconstrained."
          },
          "fieldSelector": {
            "type": "string",
            "description": "Field selector, applied server-side. Optional; omitted leaves this half of the selection unconstrained."
          },
          "gracePeriodSeconds": {
            "type": "integer",
            "minimum": 0,
            "description": "Seconds to wait before each object is removed, overriding the kind's default. 0 removes them without waiting."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": [
          "apiVersion",
          "kind",
          "namespace"
        , "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Delete Resource Collection",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_exec",
      "description": "Run one command inside a container of one named Kubernetes pod (the pods/exec subresource) and return stdout and stderr separately. Exercises the create verb on pods/exec only and always requires human approval. container is required when the pod has more than one container; the apiserver's refusal names the candidates. Output is capped at 256KiB per stream and the run at 30 seconds — a response cut by a cap says so instead of ending early.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the pod kind, e.g. \"v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to exec in, e.g. \"Pod\". A kind with no exec subresource is refused."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for pods; rejected for cluster-scoped kinds."
          },
          "name": {
            "type": "string",
            "description": "Pod name. Required; this tool runs one command in one named pod, not a selection."
          },
          "container": {
            "type": "string",
            "description": "Container to run in. Omit only when the pod has one container; the refusal for an omitted name lists the candidates."
          },
          "command": {
            "type": "array",
            "items": { "type": "string" },
            "minItems": 1,
            "description": "Array of argv to run, e.g. [\"echo\", \"hi\"]. The approval screen carries it verbatim."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "command", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Exec Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_attach",
      "description": "Attach to the process already running in a container of one named Kubernetes pod (the pods/attach subresource) and return what its streams say during a short read window. Nothing is started: this joins the existing main process rather than running a command, so there is no exit code. Exercises the create verb on pods/attach only and always requires human approval — the power is exec's, because attaching stdin to a pod whose PID 1 is a shell is indistinguishable from opening one. readSeconds defaults to 5 and may not exceed 30; stdin, when given, is written once right after attaching. Output is capped at 256KiB per stream and a cut stream says so.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the pod kind, e.g. \"v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to attach to, e.g. \"Pod\". A kind with no attach subresource is refused."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for pods; rejected for cluster-scoped kinds."
          },
          "name": {
            "type": "string",
            "description": "Pod name. Required; this tool attaches to one named pod, not a selection."
          },
          "container": {
            "type": "string",
            "description": "Container to attach to. Omit only when the pod has one container; the refusal for an omitted name lists the candidates."
          },
          "stdin": {
            "type": "string",
            "description": "Payload written to the attached process once, right after attaching. The approval screen carries it verbatim. Omit to attach read-only."
          },
          "readSeconds": {
            "type": "integer",
            "minimum": 1,
            "maximum": 30,
            "description": "How long to collect output before answering. Defaults to 5. The process keeps running after the window closes."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Attach Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_port_forward",
      "description": "Make a single round trip to one port of one named Kubernetes pod through the pods/portforward subresource: the tunnel opens, the payload is written once, the answer is read under caps, and the tunnel closes. It is not a session — nothing stays open between calls, because an approval buys one round trip (prd-approval-gate AC7); a standing tunnel is kubectl port-forward's job. Exercises the create verb on pods/portforward only and always requires human approval — this reaches pod ports a network policy closed, so the approval screen carries the port and the payload verbatim. readSeconds defaults to 5 and may not exceed 30; the answer is capped at 256KiB and a cut answer says so.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the pod kind, e.g. \"v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to forward to, e.g. \"Pod\". A kind with no portforward subresource is refused."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for pods; rejected for cluster-scoped kinds."
          },
          "name": {
            "type": "string",
            "description": "Pod name. Required; this tool forwards to one named pod, not a selection."
          },
          "port": {
            "type": "integer",
            "minimum": 1,
            "maximum": 65535,
            "description": "Pod port to reach. Required, and shown on the approval screen — it is most of what an operator is judging."
          },
          "payload": {
            "type": "string",
            "description": "Bytes to write once, as text. The approval screen carries it verbatim. Omit to send nothing and just read what the port says on connect."
          },
          "payloadBase64": {
            "type": "string",
            "description": "Bytes to write once, base64-encoded, for payloads that are not text. Mutually exclusive with payload."
          },
          "readSeconds": {
            "type": "integer",
            "minimum": 1,
            "maximum": 30,
            "description": "How long to read the answer before closing. Defaults to 5. The tunnel closes when the call returns either way."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "port", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Port Forward Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "resource_proxy",
      "description": "Reach the HTTP endpoint of one named Kubernetes Pod, Service or Node through the apiserver's proxy subresource. The verb it exercises follows the HTTP method (GET->get, POST->create, PUT->update, PATCH->patch, DELETE->delete) on <kind>/proxy, and every method requires human approval — including GET. There is no path allowlist: the (verb, resource) pair cannot say what a proxy call does, so the path is carried verbatim on the approval screen instead, and kubelet's high-power endpoints on nodes/proxy (/exec, /attach, /portForward, /run, /logs, /containerLogs) are marked there rather than blocked. A Pod or Service port other than the default is chosen with port. The target's own HTTP status is reported as the answer — a 404 from what is being proxied to is not a failure of this tool. The body is capped at 256KiB and a cut body says so; readSeconds defaults to 10 and may not exceed 30.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "apiVersion": {
            "type": "string",
            "description": "Group/version of the kind, e.g. \"v1\"."
          },
          "kind": {
            "type": "string",
            "description": "Kind to reach: \"Pod\", \"Service\" or \"Node\". Anything else is refused."
          },
          "namespace": {
            "type": "string",
            "description": "Namespace. Required for Pod and Service; rejected for the cluster-scoped Node."
          },
          "name": {
            "type": "string",
            "description": "Object name. Required; this tool reaches one named object, not a selection. The object's name alone — a port goes in port, not after a colon here."
          },
          "port": {
            "type": ["integer", "string"],
            "description": "Pod or Service port to reach: a number (1-65535), or for a Service also a named service port (e.g. \"metrics\") — the apiserver resolves names only for Services. Optional; omitted = the apiserver's default (the first declared port). Refused for Node, whose proxy always reaches the kubelet. Shown on the approval screen next to the path."
          },
          "method": {
            "type": "string",
            "enum": ["GET", "POST", "PUT", "PATCH", "DELETE"],
            "description": "HTTP method. The RBAC verb this call spends follows it."
          },
          "path": {
            "type": "string",
            "description": "Path to reach on the target, starting with \"/\", query string included (e.g. \"/metrics\" or \"/exec/ns/pod/c?command=id\"). Shown verbatim on the approval screen — it is the only thing that says what this call does."
          },
          "body": {
            "type": "string",
            "description": "Request body as text. Carried verbatim on the approval screen."
          },
          "bodyBase64": {
            "type": "string",
            "description": "Request body, base64-encoded, for bytes that are not text. Mutually exclusive with body."
          },
          "contentType": {
            "type": "string",
            "description": "Content-Type for the request body. Ignored when no body is sent."
          },
          "readSeconds": {
            "type": "integer",
            "minimum": 1,
            "maximum": 30,
            "description": "How long to read the answer before closing. Defaults to 10. A follow-mode endpoint is reachable, so this is what ends the call."
          },
          "reason": {
            "type": "string",
            "maxLength": 2000,
            "description": "운영자의 승인 화면에 그대로 보이는, 이 호출을 하려는 이유. 한국어 한두 문장. 필수 — 이 도구의 호출은 언제나 사람의 승인을 거친다."
          }
        },
        "required": ["apiVersion", "kind", "name", "method", "path", "reason"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Proxy Resource",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": false
      }
    },
    {
      "name": "dear_baby_reset_user",
      "description": "Reset dear-baby onboarding for the user with the given email by exec'ing the bundled /reset-user CLI inside a running dear-baby backend pod. Clears onboarded_at, due_date, voice coachmark dismissal, first_record_at, and ai_preview. Records themselves are preserved.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "namespace": {
            "type": "string",
            "description": "Namespace where the dear-baby backend is deployed."
          },
          "email": {
            "type": "string",
            "description": "Email of the user whose onboarding should be reset."
          },
          "selector": {
            "type": "string",
            "description": "Label selector for the backend pod. Defaults to 'app=dear-baby'."
          },
          "container": {
            "type": "string",
            "description": "Container name inside the pod. Defaults to 'backend'."
          }
        },
        "required": ["namespace", "email"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Reset dear-baby User",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": true,
        "openWorldHint": false
      }
    },
    {
      "name": "github_app_installation_token",
      "description": "Mint a short-lived GitHub App installation access token (valid ~1 hour) for the installation configured on the server. Optionally scope the token to a subset of installed repositories and/or a subset of the App's permissions. Returns the token as a text/plain .env file (GITHUB_TOKEN=...) with expiry and scope as comments. A GitHub Actions caller cannot get a token carrying the workflows permission (named, or implied by omitting permissions) for its own repository (named, or implied by omitting repositories). Requires GITHUB_APP_CLIENT_ID, GITHUB_APP_INSTALLATION_ID, and GITHUB_APP_PRIVATE_KEY (inline PEM) on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "repositories": {
            "type": "array",
            "items": { "type": "string" },
            "description": "Optional list of repository names (without owner) to restrict the token to. Each repo must be installed for the App. Omit to grant access to all installed repos — or, for a GitHub Actions caller whose rule sets githubToken caps, to the repositories of the cap the request fits; naming repositories that fit no single cap is refused. A cap that excludes repositories instead of listing them is met only by naming the repositories."
          },
          "permissions": {
            "type": "object",
            "description": "Optional map of permission name to access level (e.g. { \"contents\": \"read\", \"pull_requests\": \"write\" }). Must be a subset of the App's installed permissions. A GitHub Actions caller whose rule sets githubToken caps gets the permissions of the cap the request fits when this is omitted and may not exceed them; a request that fits more than one cap must name both repositories and permissions.",
            "additionalProperties": { "type": "string" }
          }
        },
        "additionalProperties": false
      },
      "annotations": {
        "title": "GitHub App Installation Token",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "github_commit_status_request",
      "description": "Ask the owner to approve one GitHub commit status, and return at once. The request — repository, sha, state, context, description, target_url — is stored in PocketAide (dlddu/pocket-aide) for the person who registered this server as a caller there; they get a push notification and approve or reject it in the PocketAide app. Only when they approve does PocketAide write the status to GitHub, with its own GitHub App. This tool never writes to GitHub and returns no credential: a successful result means the approval was requested, not that the status exists. Watch the commit's statuses (or the pull request's checks) to learn the outcome, and carry on once the status appears; a rejected request writes nothing. Only contexts starting with one of the prefixes in GITHUB_COMMIT_STATUS_CONTEXT_PREFIXES may be requested, and a deployment without that setting refuses every call. Uses the same PocketAide address and service account token as the approval gate (APPROVAL_GATE_URL).",
      "inputSchema": {
        "type": "object",
        "properties": {
          "repository": {
            "type": "string",
            "description": "Repository as owner/name, e.g. \"dlddu/homelab-k3s-mcp\". PocketAide's GitHub App must be installed on it for the approval to be written."
          },
          "sha": {
            "type": "string",
            "description": "Full 40-character hex commit SHA, usually a pull request's head. Short SHAs, branches and tags are rejected."
          },
          "state": {
            "type": "string",
            "enum": ["error", "failure", "pending", "success"],
            "description": "Status state to write once approved."
          },
          "context": {
            "type": "string",
            "description": "Status label, e.g. \"review/manual-approval\". Must start with one of the server's allowed prefixes; 255 characters or fewer."
          },
          "description": {
            "type": "string",
            "description": "Short human-readable status description, 140 characters or fewer."
          },
          "target_url": {
            "type": "string",
            "description": "Absolute http(s) URL the status links to, e.g. the pull request."
          },
          "requester": {
            "type": "string",
            "description": "Who is asking, written by you: the person or agent and what it is working on (e.g. \"Claude Code 세션 — pocket-aide PR #405 검토\"). 1 to 200 characters after trimming. Shown on the approval screen as written; not verified."
          },
          "explanation": {
            "type": "string",
            "description": "Optional: why this status should be written, in one or two Korean sentences. Shown to the approver as the agent's unverified explanation; 2000 characters or fewer."
          }
        },
        "required": ["repository", "sha", "state", "context", "requester"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Request GitHub Commit Status Approval",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "aws_config_get",
      "description": "Fetch the AWS config file from the preconfigured S3 bucket and return its contents. The bucket and key are fixed on the server via AWS_CONFIG_S3_BUCKET and AWS_CONFIG_S3_KEY, so this tool takes no arguments. The server reads the object using credentials obtained by assuming AWS_CONFIG_ROLE_ARN via STS; the base credentials for that AssumeRole call come from the default AWS credential chain (the instance profile in production). Returns the object contents as text plus metadata (size, content type, ETag, last-modified).",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "Get AWS Config File",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "opensearch_search",
      "description": "Full-text search over the preconfigured OpenSearch collection. Provide 'query' (the search text); optionally scope the search to a single index with 'index' (omitted = every index in the collection) and control the result count with 'size' (default 10, maximum 50 — larger values are rejected, not clamped). Returns matching documents with their index, id, relevance score, and body (_source).",
      "inputSchema": {
        "type": "object",
        "properties": {
          "query": {
            "type": "string",
            "description": "Full-text search query."
          },
          "index": {
            "type": "string",
            "description": "Index to search. Optional; omitted = every index in the collection."
          },
          "size": {
            "type": "integer",
            "minimum": 1,
            "maximum": 50,
            "description": "Maximum number of hits to return. Defaults to 10; values above 50 are rejected."
          }
        },
        "required": ["query"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Search OpenSearch",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "opensearch_document_put",
      "description": "Index (upsert) a JSON document into an index of the preconfigured OpenSearch collection. Provide 'index' and 'document' (a JSON object); optionally provide 'id' to upsert that exact document — re-putting an existing id overwrites it (result 'updated'), while omitting 'id' auto-generates one (result 'created'). The target index is created automatically on first write. The document becomes searchable after the next refresh, not instantly. Returns index, id, and result.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "index": {
            "type": "string",
            "description": "Target index. Created automatically if it does not exist."
          },
          "document": {
            "type": "object",
            "description": "The JSON document body to index."
          },
          "id": {
            "type": "string",
            "description": "Document id. Optional; when set, an existing document with the same id is overwritten (upsert). Omitted = auto-generated id."
          }
        },
        "required": ["index", "document"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Put OpenSearch Document",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "opensearch_document_delete",
      "description": "Delete a single document by id from an index of the preconfigured OpenSearch collection. Returns result 'deleted', or 'not_found' when the document (or index) does not exist — repeated deletes of the same id converge on 'not_found'. Only single-document deletion is exposed: no index deletion and no delete-by-query.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "index": {
            "type": "string",
            "description": "Index containing the document."
          },
          "id": {
            "type": "string",
            "description": "Id of the document to delete."
          }
        },
        "required": ["index", "id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Delete OpenSearch Document",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "db_query",
      "description": "Run one read-only SQL statement on a named SQLite database kept by the docstore backend (the same server as the opensearch_* tools, which keeps SQL databases next to its indices). Provide 'database' and 'sql'; bind values with ? or ?N placeholders and 'params' (strings, numbers, booleans as 0/1, null; arrays and objects are bound as their JSON text, so json_extract works on them). Statements that would write (INSERT, UPDATE, DELETE, CREATE, ...) are refused here: use db_exec. Returns columns, rows (one array per row; blobs as {\"$base64\": ...}), row_count and truncated — rows stop at 'max_rows' (default 1000, maximum 10000) or about 1 MiB, and truncated says whether more were left. A database that does not exist yet is an error, not an empty result. A database another tenant shares with the caller is read under the same name. Statements are interrupted after 30 seconds.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "database": {
            "type": "string",
            "description": "Database name: 1-64 of [a-z0-9_-], starting with a letter or digit."
          },
          "sql": {
            "type": "string",
            "description": "Exactly one read-only SQLite statement (SELECT, WITH ... SELECT, read-only PRAGMA)."
          },
          "params": {
            "type": "array",
            "description": "Positional values for the ? / ?N placeholders. Optional."
          },
          "max_rows": {
            "type": "integer",
            "minimum": 1,
            "maximum": 10000,
            "description": "Maximum rows to return. Defaults to 1000."
          }
        },
        "required": ["database", "sql"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Query docstore SQL Database",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "db_exec",
      "description": "Change a named SQLite database kept by the docstore backend: create tables and indexes, insert, update, delete. The database is created on first use. With 'params' (an array, possibly empty) 'sql' must be exactly one statement and its ? / ?N placeholders are bound from params; without 'params' the whole text runs as a batch of statements (e.g. CREATE TABLE ...; CREATE INDEX ...;). Each call is its own unit of work: wrap several statements in BEGIN; ... COMMIT; inside one batch to make them atomic — a transaction left open when the call ends is rolled back and reported as an error, and a failing batch rolls back its own transaction. Returns rows_affected (all rows changed by the call) and last_insert_rowid. Constraint violations, syntax errors, a locked database and the 30-second statement limit come back as errors with SQLite's message. A database shared with the caller read-only is refused. Use db_query to read rows.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "database": {
            "type": "string",
            "description": "Database name: 1-64 of [a-z0-9_-], starting with a letter or digit. Created if it does not exist."
          },
          "sql": {
            "type": "string",
            "description": "One statement when params is given; otherwise a batch of statements separated by semicolons."
          },
          "params": {
            "type": "array",
            "description": "Positional values for the ? / ?N placeholders of a single statement. Omit to run sql as a batch."
          }
        },
        "required": ["database", "sql"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Execute on docstore SQL Database",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "grafana_token",
      "description": "Mint a short-lived Grafana Cloud token (valid 1 hour) scoped to metrics, log and trace read access, and return it with the static query endpoints and instance IDs needed to use it. The Grafana Cloud metrics (Mimir/Prometheus), logs (Loki) and traces (Tempo, queried under /tempo, e.g. /tempo/api/search with TraceQL) endpoints use HTTP Basic auth where the password is this token and the username is the data source's numeric instance ID, so the token alone is not enough. The access policy and one-hour TTL are fixed on the server, so this tool takes no arguments. Returns a text/plain .env file with GRAFANA_METRICS_URL, GRAFANA_METRICS_USER, GRAFANA_LOGS_URL, GRAFANA_LOGS_USER, GRAFANA_TRACES_URL and GRAFANA_TRACES_USER (the traces pair only when the server has GRAFANA_TRACES_URL and GRAFANA_TRACES_USER set) and GRAFANA_TOKEN (the shared password). Requires GRAFANA_ISSUER_TOKEN, GRAFANA_READ_POLICY_ID, GRAFANA_REGION, GRAFANA_METRICS_URL, GRAFANA_METRICS_USER, GRAFANA_LOGS_URL and GRAFANA_LOGS_USER on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "Grafana Cloud Read Token",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "role_get",
      "description": "Read a role: what it is responsible for and what it always has to know. Called from a session started with role_session_start it takes no arguments and returns that session's own role at the version it was started with, plus its work type; another role or version is refused, and so is a session that has no role. Called by the owner it lists the roles and the work types routed to them, or with 'role' returns that role's content — the current version, or 'version'. Roles are changed on the homelab-k3s-mcp admin page, not through a tool.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "role": {
            "type": "string",
            "minLength": 1,
            "description": "Role name. Owner only; omit to list the roles."
          },
          "version": {
            "type": "integer",
            "minimum": 1,
            "description": "A version of 'role'. Omitted = the current one."
          }
        },
        "additionalProperties": false
      },
      "annotations": {
        "title": "Get Role",
        "readOnlyHint": true,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "role_session_start",
      "description": "Start a session that works as a role. 'workType' names the kind of work; the server finds the role that does it and pins the session to that role's current version for as long as it lives — later versions reach only sessions started later. The role is recorded before 'prompt' is sent, so no turn runs without it; if it cannot be recorded, the new session is deleted and nothing is sent. 'prompt' is the session's first input, the same payload session_write takes (for a 'shell' session include the trailing newline); omitted, the session waits for a session_write. Answers the session with its role and version and, when a prompt was given, 'prompt' with 'sent' — false with an 'error' means the session is ready and bound but the prompt still has to go through session_write. Like session_create it waits at most about 20 seconds and then answers 'pending': true while provisioning, recording and the prompt go on; poll session_list and do not start it again. Only the owner may call it; a session is refused. role_get lists the work types. Requires a docstore with tenants and SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "workType": {
            "type": "string",
            "minLength": 1,
            "description": "Kind of work, as role_get lists it."
          },
          "name": {
            "type": "string",
            "minLength": 1,
            "description": "Display name. Leading and trailing whitespace is trimmed; at least one non-whitespace character is required."
          },
          "workloadType": {
            "type": "string",
            "minLength": 1,
            "description": "Workload the session runs, as in session_create; here it has no default. Immutable after creation."
          },
          "prompt": {
            "type": "string",
            "minLength": 1,
            "description": "First input of the session, sent once its role is recorded."
          },
          "model": {
            "type": "string",
            "description": "Model for an agent session. Omit to use the platform default. Not allowed for 'shell', and refused by the control plane for a type that takes no model choice."
          },
          "plugins": {
            "type": "array",
            "minItems": 1,
            "items": {
              "type": "string"
            },
            "description": "Marketplace plugins for this session, as in session_create."
          },
          "memoryMultiplier": {
            "type": "integer",
            "enum": [1, 2, 4, 8, 16, 32],
            "description": "Multiplies the workload container's memory, as in session_create."
          }
        },
        "required": ["workType", "name", "workloadType"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Start Role Session",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "session_create",
      "description": "Create a new session-platform session. The control plane provisions a dedicated workload pod for it and waits until that pod's agent answers. This call waits at most about 20 seconds: when the pod is Ready by then it returns the session already 'active' with its 'pod', ready for session_write and session_read; when it is not (a cold image pull, or a pod waiting for a node to scale up), it returns isError=false with 'pending': true, a session whose state is 'starting', and a 'message'. Provisioning continues on the control plane after a pending answer, so do not call session_create again for it — poll session_list for the session's name, which appears there once it is active; until then session_list also reports the create under 'pendingCreates' with its state — 'starting', 'created' with the id, or 'failed' with the control plane's error (only then create it again); if nothing has changed within about 6 minutes, provisioning failed. 'workloadType' picks the workload and is fixed for the session's lifetime: 'shell' (the default) is an interactive PTY shell, and the agent types (for example 'claude-code', 'codex-chat', 'codex-task', 'minimax-code') run one prompt per write. The types available are the ones this deployment offers, read from the control plane on each call rather than fixed here; a type it does not offer is refused before anything is created, and the refusal lists the offered ones. 'model' applies to agent types only and defaults to the platform default. 'plugins' names the marketplace plugins the session gets, for the types that load them ('claude-code', 'codex-chat', 'codex-task', 'minimax-code'); the list is exactly what the session gets, and omitted, a session of any type starts with no plugins — the platform never picks one, so name every plugin the work needs. 'memoryMultiplier' (1, 2, 4, 8, 16 or 32) picks the memory tier of the workload container over the platform default; the control plane owns the exact request and limit a tier reserves and refuses a tier it does not offer. Omitted, the session gets its type's default tier, which the control plane sets and which is above 1 for some types. The tier applies to every workload type, is kept across snapshot/restore, and changes only through session_restore or session_recover. The deployment may run sessions above 1 on dedicated nodes, so their first pod can take longer to start. Names are not unique: calling again with the same arguments creates a second session and a second pod. A blank name, an unknown workloadType or a model on a shell session is refused without creating anything. Delete sessions you no longer need with session_delete. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "name": {
            "type": "string",
            "minLength": 1,
            "description": "Display name. Leading and trailing whitespace is trimmed; at least one non-whitespace character is required."
          },
          "workloadType": {
            "type": "string",
            "minLength": 1,
            "description": "Workload the session runs: one of the types the control plane offers (an unknown one is refused with the offered list). Defaults to 'shell'. Immutable after creation."
          },
          "model": {
            "type": "string",
            "description": "Model for an agent session. Omit to use the platform default. Not allowed for 'shell', and refused by the control plane for a type that takes no model choice."
          },
          "plugins": {
            "type": "array",
            "minItems": 1,
            "items": {
              "type": "string"
            },
            "description": "Marketplace plugins for this session, by name in the platform marketplace without an '@marketplace' suffix (for example ['development']). It is exactly the session's plugins. Omitted, the session has none, whatever its type. Immutable after creation and kept across snapshot/restore. Refused by the control plane for a type that loads no plugins, such as 'shell', and for a duplicate or malformed name; an empty list or a non-string entry is refused here, as an argument error, before anything is sent. A name the marketplace does not list makes a claude-code create fail and leaves a codex-chat, codex-task or minimax-code session without plugins; minimax-code gets its K3s MCP tools only from a selected plugin that declares them (mcp-servers does), so name that plugin to get them. Null is the same as omitting it, as for the other arguments."
          },
          "memoryMultiplier": {
            "type": "integer",
            "enum": [1, 2, 4, 8, 16, 32],
            "description": "Multiplies the workload container's memory request/limit over the platform default (currently 512Mi/1Gi); 1 is that platform default. Omitted, the control plane uses the type's own default tier, which is above 1 for some types. Applies to every workload type; kept across snapshot/restore and changed only by session_restore or session_recover."
          }
        },
        "required": ["name"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Create Session",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "session_list",
      "description": "List the sessions the session-platform control plane holds. The control plane is reachable only from inside the cluster, so this tool is the way to see the inventory without an ingress or a port-forward. Takes no arguments. Returns each session's id, name, workloadType (shell or an agent type), state (active | idle | snapshot), pod (absent while a session is snapshotted and its pods are reclaimed), createdAt and lastAccess. When session_create recently answered 'pending', the result also carries 'pendingCreates': each such create's name, workloadType, startedAt and state — 'starting' while the control plane is still provisioning it, 'created' with the session id, or 'failed' with the control plane's error — plus 'finishedAt' (RFC3339) once it ended; a finished create is kept for about 15 minutes after it ends, an unanswered one is dropped about an hour after it started, and all of them are forgotten if this server restarts. Listing is passive: it does not promote an idle session, restore a snapshot, or refresh lastAccess. An empty control plane returns an empty list, not an error. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "List Sessions",
        "readOnlyHint": true,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "session_read",
      "description": "Read a session-platform session's accumulated workload output from a byte-offset cursor. A supporting agent may also return turns, or a single turn for a requested ticket, with its sequence, state and collected final answer when available. Pass 'offset' 0 (or omit it) for everything since the session started, then pass the returned 'nextOffset' to get only what has accumulated since; the same cursor always returns the same span, so reading never consumes output. What the output is depends on the session's workloadType: for 'shell' it is merged PTY stdout/stderr; for an agent type it is the conversation, not a full log of the work: the assistant's text plus diagnostics and the platform's notices. 'codex-chat' and 'codex-task' also print one line per MCP tool call and its error if it fails, but not the shell commands they run or any tool's output, so ask the session for evidence you need. Reading is NOT passive for an idle session: the control plane promotes it to active before the read. An archived (snapshot) session is refused, not restored: call session_restore first and read once session_list reports it active. The branch that served the call is reported as 'path' ('active' or 'idle->active->read') and the session is returned as it stands after the read, so the promotion is never silent. An unknown id is a not-found error, a negative offset is an argument error and an archived session is refused; none of them touches the session. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list."
          },
          "ticket": {
            "type": "string",
            "minLength": 1,
            "description": "Optional opaque ticket from session_write for this session. Request the corresponding turn alongside the output page."
          },
          "turnKey": {
            "type": "string",
            "pattern": "^[A-Za-z0-9_-]{1,128}$",
            "description": "Optional: the turnKey a session_write carried. 'turn' then answers for that write — also after the session's pod was replaced, where a ticket answers 'unknown_run'. Its state is 'queued', 'running', 'done' (with status, ended_at and, when it ended ok, final_answer), 'not_started' (taken but never run; writing the same key again queues it) or 'absent' (this session has no record of the key, which does not prove it never ran). Not together with 'ticket'."
          },
          "offset": {
            "type": "integer",
            "minimum": 0,
            "description": "Server-issued byte cursor from a previous read's nextOffset. Defaults to 0, which returns the full output accumulated since session start. Use the server's cursor rather than a computed string length."
          }
        },
        "required": ["id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Read Session Output",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "session_write",
      "description": "Inject input into a session-platform session's workload. What the payload means depends on the session's workloadType: for 'shell' it is written to the PTY's stdin (a command, or keystrokes); for an agent type ('claude-code', 'codex-chat', 'codex-task', 'minimax-code') it is queued as one prompt run, and prompts run one at a time in the order they were written. Either way the call is NON-BLOCKING — it returns once the control plane accepts the payload, not once the workload finishes — so a supporting worker can return its ticket and accepted_seq. The response carries no output and anything produced in response is recovered afterwards with session_read. Writing is NOT passive for an idle session: like session_read it promotes it to active first. An archived (snapshot) session is refused, not restored: call session_restore first and write once session_list reports it active. The branch that served the call is reported as 'path' ('active' or 'idle->active->write') and the session is returned as it stands after the write, so a write that woke a parked session is never silent. Refusals arrive distinguished: an unknown id is a not-found error, an archived session is refused without anything being sent, a payload over the per-write limit (1 MiB per prompt) and an exhausted output quota are both permanent (retrying will not help, and existing output stays readable), while a full prompt queue is the one refusal worth retrying once a queued prompt finishes. For a 'claude-code' session, 'toolApprovals': true asks for every tool call of the one turn this write queues that the platform policy allows to wait for YOUR decision — the turn stops at each such call until you approve or deny it with session_tool_approval_decide, and session_tool_approvals is where you read what is waiting. It does not widen the policy: calls the policy denies stay denied and never reach you. Omitted or false runs the turn the platform's own way, and the next write without it does too. Asking it of any other workload type is refused with an invalid-argument error and nothing is written. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list."
          },
          "payload": {
            "type": "string",
            "description": "Raw workload input. For a 'shell' session this goes to the PTY stdin, so include a trailing newline to submit a command. For an agent session this is one prompt, limited to 1 MiB of UTF-8 bytes."
          },
          "toolApprovals": {
            "type": "boolean",
            "description": "Ask for the tool calls of the one 'claude-code' turn this write queues to wait for the session owner's decision. true stops the turn at every call the platform policy allows until it is decided (read them with session_tool_approvals, decide with session_tool_approval_decide); the policy's own denials are unaffected and never put to a person. It applies to this turn only — the next write without it runs the platform's own way. The control plane refuses it on a session of another workload type without activating the session. Null is the same as omitting it, as for the other arguments."
          },
          "turnKey": {
            "type": "string",
            "pattern": "^[A-Za-z0-9_-]{1,128}$",
            "description": "Optional name of your own for the turn this write queues, for workload types that run prompts; a shell session refuses it. Writing the same key with the same payload again is safe: the session returns the first write's receipt with 'replayed': true instead of running the prompt twice, also after an error that left the outcome unknown and after its pod was replaced. The same key with a different payload is refused. The response echoes the key as 'turn_key'; without that echo the session runs an older image that does not keep keys, and a resend would run again. Read the result with session_read's 'turnKey'."
          }
        },
        "required": ["id", "payload"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Write to Session",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "session_tool_approvals",
      "description": "List the tool calls a 'claude-code' session's running turn has put to you for a decision. Only a turn queued by a session_write with 'toolApprovals': true stops this way, and only the calls the platform policy already allows reach you — a call the policy denies is denied without asking anyone, so nothing here is a way around it. Each entry carries the tool, the arguments THE MODEL asked for (an approval runs them unchanged — there is no way to edit them), 'argsHash' (a sha256 over the tool and those arguments), 'toolUseId' and 'expiresAt'; the response also carries 'epoch', which names the run of the session these calls were put up in. Pass the entry's 'id', its 'argsHash' and that 'epoch' to session_tool_approval_decide: that is how a decision is bound to the exact call you read. This call is PASSIVE — like session_list it never promotes an idle session, never restores a snapshot and does not count as an access; a session with no live pod has no running turn, so it lists nothing. The list is a point in time: a call disappears from it once decided, once its turn ends, once a snapshot closes it, or once its window passes, so read it again rather than caching ids. Refusals arrive distinguished: an unknown id is a not-found error, and a session of another workload type is an invalid-argument error. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list."
          }
        },
        "required": ["id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "List Waiting Tool Calls",
        "readOnlyHint": true,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "session_tool_approval_decide",
      "description": "Approve or deny one tool call a 'claude-code' session's running turn is waiting on. An approval lets that one call run with the arguments the model made, unchanged; a denial refuses it with your 'reason', which the model receives as the tool's result. Either way the turn goes on with the decision inside the same turn, and the session's output records what was asked, who decided and the 'note'. The decision is BOUND to the call you read: pass the 'id', the 'argsHash' and the 'epoch' exactly as session_tool_approvals reported them. A mismatch is refused rather than applied — a conflict error means the model has changed that call's arguments since you read them, or the session has restarted/been restored into a new run, and the fix is to list again and decide on what is waiting now. A call that is no longer waiting (already decided, closed with its turn, or past its window) is a not-found error, so a repeated decision changes nothing. One decision per call; there is no bulk form and no standing approval. Deciding counts as an access, like a write. Who decided is recorded as the identity this server authenticates as, not anything passed here. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list."
          },
          "approvalId": {
            "type": "string",
            "description": "The waiting call's 'id' from session_tool_approvals ('ap_' and 16 hex digits)."
          },
          "decision": {
            "type": "string",
            "enum": ["approve", "deny"],
            "description": "'approve' runs the call as the model made it; 'deny' refuses it and the model gets the reason as the tool's result."
          },
          "argsHash": {
            "type": "string",
            "description": "The 'argsHash' session_tool_approvals reported for this call. It binds the decision to the arguments you actually read."
          },
          "epoch": {
            "type": "string",
            "description": "The 'epoch' session_tool_approvals reported with the list. It binds the decision to the run of the session that put the call up."
          },
          "note": {
            "type": "string",
            "description": "Why, for the session's record; on a denial the model receives it as the tool's result. Optional. (Named 'note' rather than 'reason' because this server reserves 'reason' for the approval gate's own argument.)"
          }
        },
        "required": ["id", "approvalId", "decision", "argsHash", "epoch"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Decide a Waiting Tool Call",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "session_delete",
      "description": "Delete a session-platform session. Its accumulated output and workload state are discarded and its pods are reclaimed; this cannot be undone. Deleting does NOT activate the session first: an idle session is not promoted and a snapshotted one is not restored just to be deleted. The call returns once the control plane has removed the session and issued the pod deletion, so the pod may linger in Terminating for its grace period. Refusals arrive distinguished: an unknown id is a not-found error (already deleted or never existed — nothing to retry), while a conflict means another lifecycle operation such as a snapshot or restore holds the session and the delete is worth retrying once it finishes. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list or session_create."
          }
        },
        "required": ["id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Delete Session",
        "readOnlyHint": false,
        "destructiveHint": true,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "session_recover",
      "description": "Bring a deleted session-platform session back under its old id. Every committed snapshot (the 60-minute idle freeze or an explicit archive) leaves a record beside its archive, so a session that was deleted or lost its pod comes back as it was when it was last frozen: same id, name, workload type, model and plugins, restored into a new pod and returned 'active', ready for session_read and session_write. Work done after that last freeze is not recovered, and a session that was never frozen, or that disappeared before the platform began keeping these records, cannot be recovered (not found). When this server calls as a tenant, only that tenant's sessions can be recovered; any other id reads as not found. Refusals arrive distinguished: not found, 'still exists' when the id is a live session (nothing to recover), and unavailable when the platform cannot recover that workload type right now or no login slot is free. Requires SESSION_PLATFORM_ENDPOINT on the server. 'memoryMultiplier' (1, 2, 4, 8, 16 or 32) sets the memory tier of the recovered pod; the control plane owns the exact request and limit that tier reserves. Omitted, the session comes back at the tier its record holds. The session keeps the tier for later restores.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Id of the deleted session, as session_list or session_create reported it while it existed."
          },
          "memoryMultiplier": {
            "type": "integer",
            "enum": [1, 2, 4, 8, 16, 32],
            "description": "Optional. Memory tier of the recovered pod: the workload container's memory request/limit is the platform default times this value. Omitted keeps the tier the session had. Kept for later restores."
          }
        },
        "required": ["id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Recover Session",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "session_archive",
      "description": "Archive a session-platform session now instead of waiting for the 60-minute idle freeze. The control plane writes the session's archive (files, conversation history and accumulated output, by workload type) and reclaims its pods, leaving the session 'snapshot': it keeps its id and its output, costs no pod, and comes back with session_restore. Processes running inside a shell session do not survive the freeze; its files and output do. A claude-code session first lets its running turn finish (up to about 5 minutes). Archiving an already-archived session returns it unchanged. The archive is also what session_recover restores from, so archiving before session_delete keeps the session recoverable up to this point. This call waits at most about 20 seconds: when the archive is committed by then it returns the session 'snapshot'; when it is not, it returns isError=false with 'pending': true and a 'message', and the control plane keeps archiving — poll session_list until the session's state turns 'snapshot' rather than calling session_archive again, and do not call session_restore on it meanwhile, since that would bring it back. Refusals arrive distinguished: an unknown id is a not-found error (nothing to retry); a conflict means another lifecycle operation holds the session and is worth retrying once it finishes; unavailable means this workload type cannot be archived right now. When this server calls as a tenant, only that tenant's sessions can be archived. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list or session_create."
          }
        },
        "required": ["id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Archive Session",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "session_restore",
      "description": "Bring an archived (snapshot) session-platform session back into a fresh pod, so session_read and session_write can use it again; they refuse an archived session rather than restoring it. The control plane recreates the session's pods and applies its archive (files, conversation history and accumulated output), and the session returns 'active' under the same id, with its output cursors still valid. An idle session is simply promoted, and an active one comes back unchanged. This call waits at most about 20 seconds: when the restore finishes by then it returns the session 'active' with its 'pod'; when it does not (a fresh pod pulling its image or waiting for a node, then the archive), it returns isError=false with 'pending': true and a 'message', and the control plane keeps restoring — poll session_list until the session's state turns 'active' rather than calling session_restore again. Refusals arrive distinguished: an unknown id is a not-found error (nothing to retry); a conflict means another lifecycle operation, possibly a restore already under way, holds the session and is worth retrying once it finishes; unavailable means the platform cannot restore that workload type, or has no free login slot for it, right now. When this server calls as a tenant, only that tenant's sessions can be restored. Requires SESSION_PLATFORM_ENDPOINT on the server. 'memoryMultiplier' (1, 2, 4, 8, 16 or 32) sets the memory tier of the restored pod; the control plane owns the exact request and limit that tier reserves, and 1 returns it to the platform default. Omitted keeps the session's tier. This is the only way to change the tier of an existing session, since only a restore starts a new pod: on a session that is not archived, asking for another tier is refused and nothing changes. The session keeps the tier for later restores.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id, as reported by session_list."
          },
          "memoryMultiplier": {
            "type": "integer",
            "enum": [1, 2, 4, 8, 16, 32],
            "description": "Optional. Memory tier of the restored pod: the workload container's memory request/limit is the platform default times this value. Omitted keeps the session's tier. Applies only when an archived session is restored; on a live session another tier is refused."
          }
        },
        "required": ["id"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Restore Session",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "session_github_credentials_install",
      "description": "Install a short-lived GitHub token (about one hour) for git and gh inside a 'claude-code' or 'codex-task' session-platform session, so that session's next turns can clone, push and open pull requests. The token is issued by that session's OWN pod — its K3s MCP sidecar calls github_app_installation_token with 'repositories' and 'permissions' exactly as given here — and written straight into that session's HOME: ~/.git-credentials (with a github.com credential helper in ~/.gitconfig) and gh's ~/.config/gh/hosts.yml. The token is never returned to you and never passes through this conversation: the result carries only expiresAt, repositorySelection, permissions, the files written, the session and the 'path' that served the call. Calling again replaces that session's github.com credentials, which is how to renew them after expiry. Like session_write it brings an idle session active; an archived (snapshot) session is refused, not restored — call session_restore first. Refusals arrive distinguished: an unknown id is a not-found error; another workload type (shell, codex-chat, minimax-code) or a malformed argument is an invalid-argument error; an API error naming 503 means that session's sidecar holds no K3s MCP token, and one naming 502 means the K3s MCP was asked and issued nothing — in both cases nothing was written. When this server calls as a tenant, only that tenant's sessions can be targeted. Requires SESSION_PLATFORM_ENDPOINT on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "id": {
            "type": "string",
            "description": "Session id of the claude-code or codex-task session to install into, as reported by session_list or session_create."
          },
          "repositories": {
            "type": "array",
            "items": {
              "type": "string"
            },
            "description": "Optional repository names (without owner) to restrict the token to, as for github_app_installation_token. Omit for every repository the App is installed on."
          },
          "permissions": {
            "type": "object",
            "additionalProperties": {
              "type": "string"
            },
            "description": "Optional map of permission name to access level (e.g. { \"contents\": \"write\", \"pull_requests\": \"write\" }), as for github_app_installation_token."
          }
        },
        "required": [
          "id"
        ],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Install GitHub Credentials in Session",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "pocket_aide_notification_send",
      "description": "Send a plain push notification to the phone of the person who registered this server as a caller in PocketAide (dlddu/pocket-aide). The title and body arrive exactly as given on every device that person has registered, and PocketAide keeps the notification in that person's history together with the requester you write. requester is required: name who is asking for this notification in your own words — the person or agent and what it is working on (e.g. \"Claude Code 세션 — dear-baby 구버전 정리\" or \"reconciler 정합성 루프\"). It is shown as written and is not verified. No approval is created, so use it for status updates that need no decision (a long task finished, a job failed). The recipient is fixed by that registration and is not a parameter. Returns how many devices are registered (devices) and how many APNs accepted (sent); devices = 0 is not an error but means nobody was reached. Uses the same PocketAide address and service account token as the approval gate (APPROVAL_GATE_URL).",
      "inputSchema": {
        "type": "object",
        "properties": {
          "title": {
            "type": "string",
            "description": "Notification title, 1 to 120 characters after trimming."
          },
          "body": {
            "type": "string",
            "description": "Optional notification body. Text beyond what fits a push payload is cut and ends with an ellipsis."
          },
          "requester": {
            "type": "string",
            "description": "Who is asking for this notification, written by you: the person or agent and what it is working on. 1 to 200 characters after trimming. Shown in PocketAide's notification history as written; not verified."
          }
        },
        "required": ["title", "requester"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Send PocketAide Notification",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    },
    {
      "name": "pocket_aide_chat_presence_get",
      "description": "Ask whether the person who registered this server as a caller in PocketAide (dlddu/pocket-aide) is looking at its chat screen right now. Use it to choose how to reach them: while they are present, an answer in the chat is read at once and a push would be redundant; while they are away, pocket_aide_notification_send is what actually reaches them. Presence comes from that screen's own polling — PocketAide counts the chat screen as present for 45 seconds after its last read — so it means 'the chat screen was open within the last 45 seconds', not 'the phone is unlocked'. Returns present (true while inside that window), last_seen_at (unix seconds of the last read, or null when PocketAide has not seen that screen at all — null means unknown, whereas present=false with a time means they were there and left) and ttl_seconds (the window, 45). Takes no arguments: the subject is fixed by that caller registration, and no other person's presence can be asked for. This tool only reads — it creates no approval request, sends no notification and does not disturb the owner. Uses the same PocketAide address and service account token as the approval gate (APPROVAL_GATE_URL).",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "Get PocketAide Chat Presence",
        "readOnlyHint": true,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "pocket_aide_chat_diagnostics_get",
      "description": "Read what PocketAide's chat screen (dlddu/pocket-aide) noticed about recent gestures on it, for the person who registered this server as a caller. This exists to chase one reported fault — a tap or a long press on a long AI answer does nothing, while the same gesture on a short one works, and the copy chip under it fails only sometimes — so the events say which layer of the screen saw the pointer, where against the bubble it landed, how far it travelled and whether a handler ran. Each event has at (unix milliseconds on the device), kind (pointer_down, pointer_up, pointer_cancel, selection_shown, selection_gone, link_handler, system_open, copy_handler), surface (list, bubble, text, link, chip, my_bubble, queued_bubble, avatar, list_end_button) and, where they apply, bubble_height (le_1vp, 1_2vp, gt_2vp — the bubble against the list's viewport), zone (text, rule, chip, inside, below_8dp, below_24dp, outside — where the press was against the bubble it was on or under, as a bucket and never a coordinate), travel (le_8dp, 8_24dp, gt_24dp), duration (le_200ms, 200_600ms, gt_600ms), reason (activity_not_found, security, other), streaming, scrolling, ok and target (a digest the phone computed, so the same address can be recognised across trials without the address being recorded). Read the chain: pointer_down on list and bubble but not text means the touch never reached the text; all three then pointer_cancel with gt_24dp means it reached it and was cancelled; a pointer_down on list_end_button with zone=chip means the button floating over the list's corner took a press aimed at the copy chip; zone=rule or below_8dp with no copy_handler means the press missed the chip by a few pixels; pointer_down on link then no link_handler means the link's glyphs were pressed and the gesture was taken on the way; link_handler with system_open ok=false means the link was pressed and the system would not open it. Also returns count, dropped and capacity (how many events PocketAide's per-user cap pushed out before they were read, and what that cap is — dropped above 0 means the beginning of the window is missing, so read the chain as incomplete) and retention_seconds (PocketAide keeps these events for two hours and nothing longer). It carries no message text, no address, no clipboard and no credential — PocketAide refuses to store anything outside that vocabulary. Takes no arguments: the subject is fixed by the caller registration, no other person's or session's events can be asked for, and this is not a general log reader — it returns only that one buffer. This tool only reads — it creates no approval request, sends no notification and does not disturb the owner; emptying the buffer is the app's own doing, on the chat screen opening. Uses the same PocketAide address and service account token as the approval gate (APPROVAL_GATE_URL).",
      "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": false
      },
      "annotations": {
        "title": "Get PocketAide Chat Diagnostics",
        "readOnlyHint": true,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "pocket_aide_app_update_get",
      "description": "Read which copies of the PocketAide Android app (dlddu/pocket-aide) the person who registered this server as a caller has installed, the newest build they may install without the Play Store, and how recent updates went. Without update_id it returns installations (installation_id, name, version_code — the version that copy last reported running — sdk_int, direct_update, reported_at), latest_release (version_code, sha256, commit_sha, or null when nothing is published) and requests. With update_id it returns that one update. state is REQUESTED (accepted, the app has not picked it up — it looks every 15 seconds while it is open on screen), DOWNLOADING, AWAITING_USER (the phone is asking the person to confirm; reason install_permission means they must first allow this app to install apps), INSTALLED (the new version has started and reported itself), FAILED (see reason: offline, download_failed, integrity_mismatch, signature_mismatch, wrong_package, not_newer, incompatible, storage, blocked, conflict, install_failed), CANCELLED (the person declined) or EXPIRED (an hour without progress). current_version is what the phone really runs, so report an update as done only when state is INSTALLED. Only that person's own devices are visible. This tool only reads.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "update_id": {
            "type": "string",
            "pattern": "^[0-9a-f]{32}$",
            "description": "Optional: request.id returned by pocket_aide_app_update_start. Omit for the overview."
          }
        },
        "additionalProperties": false
      },
      "annotations": {
        "title": "Get PocketAide App Updates",
        "readOnlyHint": true,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "pocket_aide_app_update_start",
      "description": "Start an update of the PocketAide Android app on one device of the person who registered this server as a caller, without opening the Play Store. Call it only when that person asked for the update. First call pocket_aide_app_update_get, then pass the installation_id of the device they mean and the version_code of latest_release. It only leaves a request: the app on the phone downloads the published build, checks it, and the phone itself asks the person to confirm; nothing here can skip that. Asking again for the same device and version joins the update already under way (created = false) instead of starting another. Refused with a reason: not_found (not this person's device, or not a published version), unsupported_installation (that build has no direct update — it has to be updated through Play once), not_newer, incompatible, other_update_active. There is no URL parameter: only builds published by PocketAide's own release workflow can be installed. A success means the request was accepted, not that the app was updated; follow request.id with pocket_aide_app_update_get.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "installation_id": {
            "type": "string",
            "pattern": "^[0-9a-f]{32}$",
            "description": "installation_id of the device to update, from pocket_aide_app_update_get."
          },
          "version_code": {
            "type": "integer",
            "minimum": 1,
            "description": "version_code of the published release to install."
          },
          "requester": {
            "type": "string",
            "description": "Who is asking, written by you: the person or agent and what it is working on. 1 to 200 characters after trimming. Shown on the phone as written; not verified."
          }
        },
        "required": ["installation_id", "version_code", "requester"],
        "additionalProperties": false
      },
      "annotations": {
        "title": "Start PocketAide App Update",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": true,
        "openWorldHint": true
      }
    },
    {
      "name": "drop_token_issue",
      "description": "Issue a short-lived API token for drop (dlddu/drop), the homelab file share that keeps files up to 30 days and hands them out by id + password. This tool ONLY issues the token: it never sends or receives file contents, and it has no file or content parameter. Do the actual upload and download yourself with curl in a shell, using the command templates returned in usage (export DROP_TOKEN once from usage.setup, then run the commands), and always save downloads to disk with -o — file bytes passing through tool arguments or results would be dumped into the conversation context and burn it, so they must move only through curl. Returns token, expires_at (call again once it passes), max_days (the longest retention a drop made with this token may ask for), base_url (where to send the curl requests), created_by and usage. Each call creates a new token on drop. Requires DROP_URL on the server.",
      "inputSchema": {
        "type": "object",
        "properties": {
          "valid_minutes": {
            "type": "integer",
            "minimum": 1,
            "maximum": 1440,
            "default": 60,
            "description": "How long the token stays valid, in minutes. Defaults to 60."
          },
          "max_days": {
            "type": "integer",
            "minimum": 1,
            "maximum": 30,
            "description": "Optional cap on how many days a drop uploaded with this token may be kept. Defaults to drop's own maximum (30)."
          },
          "label": {
            "type": "string",
            "maxLength": 40,
            "description": "Optional label drop records with the token, e.g. what the upload is for. 40 characters or fewer."
          }
        },
        "additionalProperties": false
      },
      "annotations": {
        "title": "Issue drop Token",
        "readOnlyHint": false,
        "destructiveHint": false,
        "idempotentHint": false,
        "openWorldHint": true
      }
    }
  ]
}`

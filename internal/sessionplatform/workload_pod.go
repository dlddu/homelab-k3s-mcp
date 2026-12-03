package sessionplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
)

type WorkloadPodTarget struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	UID       string `json:"uid"`
	Node      string `json:"node"`
}

type WorkloadPodReceipt struct {
	SessionID string            `json:"sessionId"`
	Target    WorkloadPodTarget `json:"target"`
	Outcome   string            `json:"outcome"`
}

func (u *Unavailable) ReclaimWorkloadPod(context.Context, string, WorkloadPodTarget) (*WorkloadPodReceipt, error) {
	return nil, unavailable(u.reason)
}

func (c *Client) ReclaimWorkloadPod(ctx context.Context, id string, target WorkloadPodTarget) (*WorkloadPodReceipt, error) {
	if id == "" || target.Namespace == "" || target.Name == "" || target.Node == "" || target.UID == "" {
		return nil, invalidArgument("id, namespace, name, uid and node are required")
	}
	endpoint := c.endpoint + sessionPath(id) + "/reclaim-workload-pod"
	body, err := json.Marshal(target)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.send(c.http, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	message := controlPlaneMessage(data, resp.Status)
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		return nil, conflict(message)
	case http.StatusBadRequest:
		return nil, invalidArgument(message)
	case http.StatusNotFound:
		return nil, notFound(message)
	default:
		return nil, apiError(message)
	}
	var receipt WorkloadPodReceipt
	if err := json.Unmarshal(data, &receipt); err != nil || receipt.Target != target || receipt.SessionID != id {
		return nil, apiError("unverified workload pod receipt")
	}
	switch receipt.Outcome {
	case "absent", "terminating", "accepted":
		return &receipt, nil
	default:
		return nil, apiError("unknown workload pod receipt outcome")
	}
}
